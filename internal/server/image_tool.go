package server

// 图片生成工具 generate_image：多图片源，生成后下载落盘到工作区
// generated-images/ 并走右栏/对话内预览（不只是拼个链接让用户自己开）。
//
// 图片源（source 参数 / 环境变量 IMAGE_SOURCE）：
//   - auto（默认）：先走当前模型供应商的 OpenAI 兼容 /images/generations
//     （与聊天同一 BaseURL/APIKey）；供应商不支持/无权限/Anthropic 原生
//     等失败时，自动降级到 Pollinations 免费源下载出图——用户没配图片
//     模型也能直接画，绝不让 agent 说「只能给你链接/注册不了自定义工具」。
//   - provider：只走当前供应商，失败人话报错 + 换模型建议。
//   - pollinations：只走 Pollinations 免费源（image.pollinations.ai，
//     无需注册/API Key，模型 flux/turbo；免费源有频率限制，429 时人话提示稍等）。
//   - custom：通用自定义图片源，环境变量 IMAGE_URL_TEMPLATE 给 GET 图片
//     URL 模板，占位符 {prompt}（URL 编码后）/{width}/{height}/{size}/{model}，
//     如 https://example.com/gen/{prompt}?w={width}&h={height}。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/flint-way/core/tool"
)

type imageGenTool struct {
	srv *Server
	// 以下仅测试注入：覆盖供应商端点/模型/Pollinations 基址/自定义模板/HTTP 客户端。
	baseURLOverride          string
	apiKeyOverride           string
	modelOverride            string
	pollinationsBaseOverride string
	customTemplateOverride   string
	httpClient               *http.Client
}

func (t *imageGenTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *imageGenTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "generate_image",
		Description: "生成图片并直接下载保存到工作区 generated-images/（自动在右栏「预览」打开、对话内嵌可点大图，不是只给链接）。" +
			"用户让你画图/生成图片/做一张图时必须调用本工具真正生成，绝不能回复「我没有生成图片的工具/只能拼链接给你自己开/注册不了自定义工具/做不了」。" +
			"source 可选：auto（默认，先走当前供应商 images 接口，失败自动降级 Pollinations 免费源出图）、provider（只走当前供应商）、" +
			"pollinations（只走 Pollinations 免费源，无需注册和 Key，用户说用 Pollinations/免费画图时填这个）、custom（环境变量 IMAGE_URL_TEMPLATE 配置的自定义图片源）。" +
			"model 可选：供应商源如 gpt-image-1、dall-e-3，Pollinations 源如 flux、turbo；不填自动选。" +
			"生成成功后告诉用户已生成并可在对话/右栏查看即可，不要用 markdown 贴本地路径或外部链接假装已显示；失败时如实转达人话错误。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prompt": map[string]any{
					"type":        "string",
					"description": "图片描述（越具体越好：主体、风格、构图、光线；Pollinations 免费源英文描述效果更稳，可把用户需求译成英文填）",
				},
				"source": map[string]any{
					"type":        "string",
					"enum":        []string{"auto", "provider", "pollinations", "custom"},
					"description": "可选：图片源。默认 auto（供应商优先、失败降级 Pollinations 免费源）；用户指定 Pollinations/免费源时填 pollinations",
				},
				"model": map[string]any{
					"type":        "string",
					"description": "可选：图片模型名（供应商源如 gpt-image-1、dall-e-3；Pollinations 源如 flux、turbo）",
				},
				"size": map[string]any{
					"type":        "string",
					"description": "可选：尺寸，如 1024x1024（默认）、1536x1024（横）、1024x1536（竖）",
				},
			},
			"required": []string{"prompt"},
		},
	}
}

var imageSizeRe = regexp.MustCompile(`^(\d{3,4})x(\d{3,4})$`)

// imageModelLike 判断模型名看起来是不是图片生成模型。
func imageModelLike(model string) bool {
	m := strings.ToLower(model)
	for _, kw := range []string{"image", "dall-e", "dalle", "flux", "imagen", "seedream", "midjourney", "stable-diffusion", "sdxl", "wanx", "cogview", "kolors"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

// imagesEndpoint 把供应商 BaseURL 归一为 /images/generations 完整地址。
// 兼容 BaseURL 写到主机根、含 /v1、或误写到 /chat/completions。
func imagesEndpoint(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(base), "/chat/completions") {
		base = strings.TrimSuffix(base[:len(base)-len("/chat/completions")], "/")
	}
	if base == "" {
		base = "https://api.openai.com/v1"
	} else if !regexp.MustCompile(`(?i)/v\d+[a-z]*$`).MatchString(base) {
		base += "/v1"
	}
	return base + "/images/generations"
}

type imageGenArgs struct {
	Prompt string `json:"prompt"`
	Source string `json:"source"`
	Model  string `json:"model"`
	Size   string `json:"size"`
}

func (t *imageGenTool) Execute(ctx context.Context, argument string) (string, error) {
	var args imageGenArgs
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	prompt := strings.TrimSpace(args.Prompt)
	if prompt == "" {
		return "", errors.New("prompt 不能为空（要生成什么图？）")
	}
	size := strings.TrimSpace(args.Size)
	if size == "" {
		size = "1024x1024"
	}
	m := imageSizeRe.FindStringSubmatch(size)
	if m == nil {
		return "", fmt.Errorf("size 格式不对：%s（应如 1024x1024）", size)
	}
	width, _ := strconv.Atoi(m[1])
	height, _ := strconv.Atoi(m[2])

	source := strings.ToLower(strings.TrimSpace(args.Source))
	if source == "" {
		source = strings.ToLower(strings.TrimSpace(os.Getenv("IMAGE_SOURCE")))
	}
	if source == "" {
		source = "auto"
	}
	switch source {
	case "auto", "provider", "pollinations", "custom":
	default:
		return "", fmt.Errorf("source 不对：%s（应为 auto/provider/pollinations/custom）", source)
	}

	client := t.httpClient
	if client == nil {
		client = &http.Client{Timeout: 180 * time.Second}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()

	switch source {
	case "pollinations":
		img, label, err := t.fetchPollinations(reqCtx, client, prompt, strings.TrimSpace(args.Model), width, height)
		if err != nil {
			return "", err
		}
		return t.saveImage(img, label, size)
	case "custom":
		img, label, err := t.fetchCustom(reqCtx, client, prompt, strings.TrimSpace(args.Model), width, height, size)
		if err != nil {
			return "", err
		}
		return t.saveImage(img, label, size)
	case "provider":
		img, label, err := t.fetchProvider(reqCtx, client, prompt, strings.TrimSpace(args.Model), size)
		if err != nil {
			return "", err
		}
		return t.saveImage(img, label, size)
	default: // auto：供应商优先，失败降级 Pollinations 免费源
		img, label, err := t.fetchProvider(reqCtx, client, prompt, strings.TrimSpace(args.Model), size)
		if err == nil {
			return t.saveImage(img, label, size)
		}
		providerErr := err
		// 用户显式指定的供应商图片模型名不带去 Pollinations（那边认 flux/turbo）。
		pimg, plabel, perr := t.fetchPollinations(reqCtx, client, prompt, "", width, height)
		if perr != nil {
			return "", fmt.Errorf("当前供应商生成图片失败，已自动改用 Pollinations 免费源也失败。供应商错误：%v；Pollinations 错误：%v", providerErr, perr)
		}
		out, serr := t.saveImage(pimg, plabel, size)
		if serr != nil {
			return "", serr
		}
		return out + "（注：当前供应商不支持图片生成，已自动改用 Pollinations 免费源出图，无需注册/Key；免费源有频率限制。）", nil
	}
}

// fetchProvider 走当前供应商 OpenAI 兼容 /images/generations。
func (t *imageGenTool) fetchProvider(ctx context.Context, client *http.Client, prompt, argModel, size string) ([]byte, string, error) {
	baseURL, apiKey, chatModel := t.baseURLOverride, t.apiKeyOverride, ""
	if t.srv != nil && t.srv.agent != nil {
		chatModel = t.srv.agent.Model
		if baseURL == "" {
			baseURL = t.srv.agent.BaseUrl
		}
		if apiKey == "" {
			apiKey = t.srv.agent.ApiKey
		}
	}
	model := argModel
	if model == "" {
		model = t.modelOverride
	}
	if model == "" {
		model = strings.TrimSpace(os.Getenv("IMAGE_MODEL"))
	}
	if model == "" && imageModelLike(chatModel) {
		model = chatModel
	}
	if model == "" {
		model = "gpt-image-1"
	}

	host := ""
	if u, err := url.Parse(baseURL); err == nil {
		host = u.Host
	}
	if strings.Contains(host, "anthropic.com") {
		return nil, "", fmt.Errorf("当前供应商是 Anthropic 原生接口，它没有图片生成接口，生成不了图片。"+
			"建议：在设置→模型里换一个支持图片生成的供应商（如 OpenAI 或其兼容网关，图片模型 gpt-image-1 / dall-e-3），"+
			"或用 source=pollinations 走免费源。当前聊天模型：%s", chatModel)
	}

	endpoint := imagesEndpoint(baseURL)
	reqBody, _ := json.Marshal(map[string]any{
		"model":  model,
		"prompt": prompt,
		"n":      1,
		"size":   size,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("图片生成请求失败（供应商 %s）：%v。请检查网络/供应商地址，或在设置→模型里换支持图片生成的供应商后重试", hostOr(endpoint), err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", imageGenHTTPError(resp.StatusCode, body, model, chatModel, hostOr(endpoint))
	}

	var out struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Data) == 0 {
		return nil, "", fmt.Errorf("供应商返回了无法识别的图片结果（模型 %s）：%s", model, truncateRunes(string(body), 300))
	}
	var img []byte
	if out.Data[0].B64JSON != "" {
		img, err = base64.StdEncoding.DecodeString(out.Data[0].B64JSON)
		if err != nil {
			return nil, "", fmt.Errorf("图片数据解码失败：%w", err)
		}
	} else if out.Data[0].URL != "" {
		img, err = downloadImage(ctx, client, out.Data[0].URL)
		if err != nil {
			return nil, "", err
		}
	} else {
		return nil, "", errors.New("供应商返回的图片结果为空（既无 b64_json 也无 url）")
	}
	if sniffImageExt(img) == "" {
		return nil, "", fmt.Errorf("供应商返回的不是可识别图片（模型 %s）：%s", model, truncateRunes(string(img), 200))
	}
	return img, "模型 " + model, nil
}

// pollinationsURL 拼 Pollinations 免费源图片 URL。
func (t *imageGenTool) pollinationsURL(prompt, model string, width, height int) string {
	base := strings.TrimRight(strings.TrimSpace(t.pollinationsBaseOverride), "/")
	if base == "" {
		base = "https://image.pollinations.ai"
	}
	q := url.Values{}
	q.Set("width", strconv.Itoa(clampImageDim(width)))
	q.Set("height", strconv.Itoa(clampImageDim(height)))
	q.Set("nologo", "true")
	q.Set("seed", strconv.FormatInt(time.Now().UnixNano()%1000000000, 10))
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "flux", "turbo", "kontext":
		q.Set("model", strings.ToLower(strings.TrimSpace(model)))
	}
	return base + "/prompt/" + url.PathEscape(prompt) + "?" + q.Encode()
}

func clampImageDim(n int) int {
	if n < 256 {
		return 256
	}
	if n > 2048 {
		return 2048
	}
	return n
}

// fetchPollinations 从 Pollinations 免费源下载图片（无需注册/Key）。
func (t *imageGenTool) fetchPollinations(ctx context.Context, client *http.Client, prompt, model string, width, height int) ([]byte, string, error) {
	img, err := downloadImageChecked(ctx, client, t.pollinationsURL(prompt, model, width, height), "Pollinations 免费源")
	if err != nil {
		return nil, "", err
	}
	label := "Pollinations 免费源"
	if model != "" {
		label += "（" + model + "）"
	}
	return img, label, nil
}

// fetchCustom 走 IMAGE_URL_TEMPLATE 自定义图片源（GET 返回图片字节）。
func (t *imageGenTool) fetchCustom(ctx context.Context, client *http.Client, prompt, model string, width, height int, size string) ([]byte, string, error) {
	tpl := strings.TrimSpace(t.customTemplateOverride)
	if tpl == "" {
		tpl = strings.TrimSpace(os.Getenv("IMAGE_URL_TEMPLATE"))
	}
	if tpl == "" {
		return nil, "", errors.New("还没配置自定义图片源：请设置环境变量 IMAGE_URL_TEMPLATE 为 GET 图片 URL 模板，" +
			"占位符 {prompt}/{width}/{height}/{size}/{model}，如 https://example.com/gen/{prompt}?w={width}&h={height}；" +
			"或改用 source=pollinations 免费源 / source=auto")
	}
	u := strings.NewReplacer(
		"{prompt}", url.PathEscape(prompt),
		"{width}", strconv.Itoa(width),
		"{height}", strconv.Itoa(height),
		"{size}", size,
		"{model}", url.PathEscape(model),
	).Replace(tpl)
	img, err := downloadImageChecked(ctx, client, u, "自定义图片源")
	if err != nil {
		return nil, "", err
	}
	return img, "自定义图片源", nil
}

// saveImage 落盘到工作区 generated-images/ 并返回带预览相对路径标记的结果。
func (t *imageGenTool) saveImage(img []byte, label, size string) (string, error) {
	workDir := ""
	if t.srv != nil {
		workDir = t.srv.currentWorkDir()
	}
	if workDir == "" && t.srv != nil && t.srv.agent != nil {
		workDir = t.srv.agent.WorkDir
	}
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	dir := filepath.Join(workDir, "generated-images")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建图片目录失败：%w", err)
	}
	ext := sniffImageExt(img)
	if ext == "" {
		ext = "png"
	}
	name := fmt.Sprintf("img-%s-%s.%s", time.Now().Format("20060102-150405"), strings.TrimPrefix(newPersonalID(""), "_"), ext)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, img, 0o644); err != nil {
		return "", fmt.Errorf("保存图片失败：%w", err)
	}
	// 显式标记工作区相对路径：流式 tool 事件与历史会话重建靠它
	// 定位预览图（generatedImageRelPath），不靠猜绝对路径。
	relPath := filepath.ToSlash(filepath.Join("generated-images", name))
	return fmt.Sprintf("图片已生成并保存：%s（%s，尺寸 %s，%d KB）。图片预览路径（工作区相对）：%s。图片已自动在右栏「预览」打开、对话内嵌可点大图，告诉用户已生成并可在对话/右栏查看即可。",
		path, label, size, len(img)/1024, relPath), nil
}

func hostOr(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
		return u.Host
	}
	return endpoint
}

// imageGenHTTPError 把供应商错误翻译成人话 + 换模型建议，保留原始错误摘要。
func imageGenHTTPError(status int, body []byte, model, chatModel, host string) error {
	raw := truncateRunes(strings.TrimSpace(string(body)), 300)
	suggest := "建议：在设置→模型里换一个支持图片生成的供应商/模型（如 OpenAI 的 gpt-image-1、dall-e-3，或供应商自己的图片模型），" +
		"也可以让我用 model 参数指定该供应商的图片模型名重试，或用 source=pollinations 走 Pollinations 免费源（无需注册/Key）。"
	switch {
	case status == http.StatusNotFound || status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		return fmt.Errorf("当前供应商（%s）不支持用模型「%s」生成图片（HTTP %d），当前聊天模型是「%s」，聊天模型通常不能画图。%s 原始错误：%s",
			host, model, status, chatModel, suggest, raw)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("图片生成被供应商拒绝（HTTP %d，%s）：API Key 无效或该 Key 没有图片模型权限。%s 原始错误：%s",
			status, host, suggest, raw)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("图片生成被限流（HTTP 429，%s）：稍等一会儿再让我重试，或换一个供应商。原始错误：%s", host, raw)
	default:
		return fmt.Errorf("图片生成失败（HTTP %d，供应商 %s，模型 %s）。%s 原始错误：%s", status, host, model, suggest, raw)
	}
}

func downloadImage(ctx context.Context, client *http.Client, imgURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintway/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载生成图片失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载生成图片失败：HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

// downloadImageChecked 下载并校验确实是图片；429/非图片给人话错误。
func downloadImageChecked(ctx context.Context, client *http.Client, imgURL, sourceLabel string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flintway/1.0")
	req.Header.Set("Accept", "image/*")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s生成图片失败（请求没发出去）：%v。请检查网络后重试", sourceLabel, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("%s被限流（HTTP 429）：免费源有频率限制，稍等一会儿（约 1 分钟）再让我重试。原始错误：%s",
			sourceLabel, truncateRunes(strings.TrimSpace(string(body)), 200))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s生成图片失败（HTTP %d）：%s", sourceLabel, resp.StatusCode,
			truncateRunes(strings.TrimSpace(string(body)), 300))
	}
	if sniffImageExt(body) == "" {
		return nil, fmt.Errorf("%s返回的不是可识别图片：%s", sourceLabel,
			truncateRunes(strings.TrimSpace(string(body)), 200))
	}
	return body, nil
}

// sniffImageExt 按文件头识别图片类型；识别不了返回 ""。
func sniffImageExt(b []byte) string {
	switch {
	case len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "png"
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "jpg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "gif"
	default:
		return ""
	}
}
