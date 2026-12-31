package server

// 图片生成工具 generate_image：走当前模型供应商的 OpenAI 兼容
// /images/generations 接口（与聊天同一 BaseURL/APIKey，见 core
// applyModelEndpointLocked：切模型时 Agent.BaseUrl/ApiKey 同步为
// 当前供应商）。供应商/模型不支持时返回人话错误 + 换模型建议，
// 绝不让 agent 对用户说「我没有生成图片的工具」。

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
	"strings"
	"time"

	"github.com/flint-way/core/tool"
)

type imageGenTool struct {
	srv *Server
	// 以下仅测试注入：覆盖供应商端点/模型/HTTP 客户端。
	baseURLOverride string
	apiKeyOverride  string
	modelOverride   string
	httpClient      *http.Client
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
		Description: "生成图片：调用当前模型供应商的 OpenAI 兼容 images 接口（/images/generations），生成后保存到工作区 generated-images/ 并返回文件路径。" +
			"用户让你画图/生成图片/做一张图时必须调用本工具真正生成，绝不能回复「我没有生成图片的工具/做不了」。" +
			"model 可选：不填时用环境变量 IMAGE_MODEL、或当前模型本身是图片模型时用当前模型、否则默认 gpt-image-1；" +
			"若供应商不支持该模型会返回人话错误，此时把错误和建议（换支持图片的供应商/模型）如实告诉用户，不要编造图片。" +
			"生成成功后图片会自动在右栏「预览」打开、对话内嵌可点大图，告诉用户已生成并可在对话/右栏查看即可，不要用 markdown 贴本地路径假装已显示。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prompt": map[string]any{
					"type":        "string",
					"description": "图片描述（越具体越好：主体、风格、构图、光线）",
				},
				"model": map[string]any{
					"type":        "string",
					"description": "可选：图片模型名（如 gpt-image-1、dall-e-3）；用户明确指定或上次报错提示换模型时填",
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

var imageSizeRe = regexp.MustCompile(`^\d{3,4}x\d{3,4}$`)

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

func (t *imageGenTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Prompt string `json:"prompt"`
		Model  string `json:"model"`
		Size   string `json:"size"`
	}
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
	if !imageSizeRe.MatchString(size) {
		return "", fmt.Errorf("size 格式不对：%s（应如 1024x1024）", size)
	}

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
	model := strings.TrimSpace(args.Model)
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

	// 已知无 images 接口的原生端点：直接人话报错，不发注定失败的请求。
	host := ""
	if u, err := url.Parse(baseURL); err == nil {
		host = u.Host
	}
	if strings.Contains(host, "anthropic.com") {
		return "", fmt.Errorf("当前供应商是 Anthropic 原生接口，它没有图片生成接口，生成不了图片。"+
			"建议：在设置→模型里换一个支持图片生成的供应商（如 OpenAI 或其兼容网关，图片模型 gpt-image-1 / dall-e-3），"+
			"或把图片模型配置到支持 images 接口的供应商后再让我生成。当前聊天模型：%s", chatModel)
	}

	endpoint := imagesEndpoint(baseURL)
	reqBody, _ := json.Marshal(map[string]any{
		"model":  model,
		"prompt": prompt,
		"n":      1,
		"size":   size,
	})
	reqCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	client := t.httpClient
	if client == nil {
		client = &http.Client{Timeout: 180 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("图片生成请求失败（供应商 %s）：%v。请检查网络/供应商地址，或在设置→模型里换支持图片生成的供应商后重试", hostOr(endpoint), err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", imageGenHTTPError(resp.StatusCode, body, model, chatModel, hostOr(endpoint))
	}

	var out struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Data) == 0 {
		return "", fmt.Errorf("供应商返回了无法识别的图片结果（模型 %s）：%s", model, truncateRunes(string(body), 300))
	}
	var img []byte
	if out.Data[0].B64JSON != "" {
		img, err = base64.StdEncoding.DecodeString(out.Data[0].B64JSON)
		if err != nil {
			return "", fmt.Errorf("图片数据解码失败：%w", err)
		}
	} else if out.Data[0].URL != "" {
		img, err = downloadImage(reqCtx, client, out.Data[0].URL)
		if err != nil {
			return "", err
		}
	} else {
		return "", errors.New("供应商返回的图片结果为空（既无 b64_json 也无 url）")
	}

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
	name := fmt.Sprintf("img-%s-%s.%s", time.Now().Format("20060102-150405"), strings.TrimPrefix(newPersonalID(""), "_"), ext)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, img, 0o644); err != nil {
		return "", fmt.Errorf("保存图片失败：%w", err)
	}
	// 显式标记工作区相对路径：流式 tool 事件与历史会话重建靠它
	// 定位预览图（generatedImageRelPath），不靠猜绝对路径。
	relPath := filepath.ToSlash(filepath.Join("generated-images", name))
	return fmt.Sprintf("图片已生成并保存：%s（模型 %s，尺寸 %s，%d KB）。图片预览路径（工作区相对）：%s。图片已自动在右栏「预览」打开、对话内嵌可点大图，告诉用户已生成并可在对话/右栏查看即可。",
		path, model, size, len(img)/1024, relPath), nil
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
		"也可以让我用 model 参数指定该供应商的图片模型名重试。"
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

func sniffImageExt(b []byte) string {
	switch {
	case len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "png"
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "jpg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	default:
		return "png"
	}
}
