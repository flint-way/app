package tools

// 网页正文抓取工具 web_fetch：在 core http_get（整页清洗、5000 字符）
// 之上做 readability 式正文提取——去导航/页脚/脚本/广告位，优先
// article/main 区块，保留标题与段落结构，返回更长、更干净的正文。
//
// 为什么不用 Fetch MCP 预设：那需要用户机器有 uvx/python 并联网
// 下载包、起子进程，首次调用慢且多一层权限面；内置实现零依赖、
// 随 app 分发、SSRF 守卫与 http_get 同口径。JS 渲染的页面两者都
// 抓不到正文，此时工具会如实说明并建议改用 search 看摘要。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flint-way/core/tool"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/transform"
)

// WebFetchTool 抓取网页并提取正文。
type WebFetchTool struct {
	// AllowPrivateNetwork 与 core http_get 同义：默认拒绝私网/环回
	// （SSRF 守卫），仅 HTTP_ALLOW_PRIVATE_NETWORK=1 时放行。
	AllowPrivateNetwork bool
	// HTTPClient 仅测试注入。
	HTTPClient *http.Client
}

func (t *WebFetchTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *WebFetchTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "web_fetch",
		Description: "抓取一个网页并提取正文（readability 式去导航/广告/页脚，保留标题与段落）。" +
			"用户给了链接让你看/总结/引用，或 search 找到结果需要读全文时用本工具，不要用 http_get 啃整页噪声。" +
			"纯文本/JSON 接口也可用（原样返回）。需要 JS 渲染或登录的页面可能抓不到正文，工具会说明原因，此时改用 search 摘要或让用户贴内容，不要编造正文。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "完整的 http/https 网页地址",
				},
				"max_chars": map[string]any{
					"type":        "integer",
					"description": "正文返回上限（字符），默认 8000，最大 20000；长文先看前段，不够再加大重抓",
				},
			},
			"required": []string{"url"},
		},
	}
}

const (
	webFetchDefaultMaxChars = 8000
	webFetchHardMaxChars    = 20000
	webFetchMaxBodyBytes    = 4 << 20
)

func (t *WebFetchTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		URL      string `json:"url"`
		MaxChars int    `json:"max_chars"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", fmt.Errorf("参数解析失败: %w", err)
	}
	rawURL := strings.TrimSpace(args.URL)
	if rawURL == "" {
		return "", fmt.Errorf("url 不能为空（要抓哪个网页？）")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("只支持完整的 http/https 网页地址，收到的是：%s", rawURL)
	}
	maxChars := args.MaxChars
	if maxChars <= 0 {
		maxChars = webFetchDefaultMaxChars
	}
	if maxChars > webFetchHardMaxChars {
		maxChars = webFetchHardMaxChars
	}

	client := t.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout:   25 * time.Second,
			Transport: ssrfGuardTransport(t.AllowPrivateNetwork),
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("重定向次数过多")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return fmt.Errorf("重定向到了非 http/https 地址，已拦截")
				}
				return nil
			},
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Flintway/1.0; +https://github.com/flint-way/app)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,application/json;q=0.9,*/*;q=0.5")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.6")

	resp, err := client.Do(req)
	if err != nil {
		return "", webFetchNetError(rawURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, webFetchMaxBodyBytes))
	if err != nil {
		return "", fmt.Errorf("读取网页失败（%s）：%v。可以稍后重试，或改用 search 看摘要", parsed.Host, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", webFetchHTTPError(resp.StatusCode, parsed.Host)
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	text := decodeWebBody(body, contentType)

	// 非 HTML（JSON/纯文本/markdown）：原样返回，不做正文提取。
	if !strings.Contains(contentType, "html") && !looksLikeHTML(text) {
		if isBinaryContentType(contentType) {
			return "", fmt.Errorf("这个链接返回的是 %s，不是可读网页正文。若是 PDF/文档请让用户下载后用 pc_read_document 读；若是图片请直接看图。地址：%s", contentType, finalURL)
		}
		return formatWebFetch("", finalURL, strings.TrimSpace(text), maxChars), nil
	}

	title, content := extractReadable(text, finalURL)
	if len([]rune(content)) < 40 {
		return "", fmt.Errorf("这个页面没抓到正文（%s）：多半是需要 JS 渲染、登录或反爬验证的页面，静态抓取拿不到内容。"+
			"建议：改用 search 搜这个标题/链接看摘要，或让用户把正文贴过来；不要根据标题编造内容", parsed.Host)
	}
	return formatWebFetch(title, finalURL, content, maxChars), nil
}

func formatWebFetch(title, finalURL, content string, maxChars int) string {
	runes := []rune(content)
	truncated := ""
	if len(runes) > maxChars {
		content = string(runes[:maxChars])
		truncated = fmt.Sprintf("\n\n…[正文共约 %d 字符，已截断到 %d；需要后文可加大 max_chars 重抓]", len(runes), maxChars)
	}
	var b strings.Builder
	if title != "" {
		b.WriteString("标题：" + title + "\n")
	}
	b.WriteString("来源：" + finalURL + "\n\n")
	b.WriteString(content)
	b.WriteString(truncated)
	return b.String()
}

func webFetchHTTPError(status int, host string) error {
	switch {
	case status == http.StatusForbidden || status == http.StatusUnauthorized:
		return fmt.Errorf("网站拒绝了抓取（HTTP %d，%s）：多半有反爬或需要登录。建议改用 search 看摘要，或让用户在浏览器打开后把正文贴过来", status, host)
	case status == http.StatusNotFound || status == http.StatusGone:
		return fmt.Errorf("页面不存在（HTTP %d，%s）：链接可能已失效或写错了。建议用 search 重新找这个主题", status, host)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("网站限流了（HTTP 429，%s）：稍等一会儿再抓，或改用 search 看摘要", host)
	default:
		return fmt.Errorf("抓取失败（HTTP %d，%s）。可以稍后重试，或改用 search 看摘要", status, host)
	}
}

func webFetchNetError(rawURL string, err error) error {
	msg := err.Error()
	if strings.Contains(msg, "SSRF 守卫") {
		return fmt.Errorf("已拦截对内网/本机地址的抓取（%s）。如确实要抓局域网页面，需在环境里设 HTTP_ALLOW_PRIVATE_NETWORK=1 后重启", rawURL)
	}
	return fmt.Errorf("连不上这个网站（%s）：%v。请检查链接与网络，或改用 search 看摘要", rawURL, err)
}

func isBinaryContentType(ct string) bool {
	for _, kw := range []string{"application/pdf", "image/", "audio/", "video/", "application/zip", "application/octet-stream", "application/msword", "officedocument"} {
		if strings.Contains(ct, kw) {
			return true
		}
	}
	return false
}

func looksLikeHTML(s string) bool {
	head := strings.ToLower(strings.TrimSpace(s))
	if len(head) > 512 {
		head = head[:512]
	}
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html") ||
		strings.Contains(head, "<head") || strings.Contains(head, "<body")
}

var metaCharsetRe = regexp.MustCompile(`(?i)<meta[^>]+charset=["']?\s*([a-z0-9_-]+)`)

// decodeWebBody 按 Content-Type / meta charset 解码（中文站常见 GBK），
// 解不了就按 UTF-8 容错返回，绝不因编码问题整页失败。
func decodeWebBody(body []byte, contentType string) string {
	charset := ""
	if i := strings.Index(contentType, "charset="); i >= 0 {
		charset = strings.Trim(strings.SplitN(contentType[i+len("charset="):], ";", 2)[0], ` "`)
	}
	if charset == "" {
		head := body
		if len(head) > 2048 {
			head = head[:2048]
		}
		if m := metaCharsetRe.FindSubmatch(head); m != nil {
			charset = string(m[1])
		}
	}
	if charset != "" && !strings.EqualFold(charset, "utf-8") && !strings.EqualFold(charset, "utf8") {
		if enc, err := htmlindex.Get(charset); err == nil && enc != nil {
			if decoded, _, err := transform.Bytes(enc.NewDecoder(), body); err == nil {
				return string(decoded)
			}
		}
	}
	if utf8.Valid(body) {
		return string(body)
	}
	return strings.ToValidUTF8(string(body), "")
}

// ---- readability 式正文提取（启发式，无第三方解析库） ----

var (
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reTitle       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reOGTitle     = regexp.MustCompile(`(?is)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']+)["']`)
	reH1          = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`)
	reAnyTag      = regexp.MustCompile(`(?s)<[^>]+>`)
	reLink        = regexp.MustCompile(`(?is)<a\s[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>`)
	reBlock       = regexp.MustCompile(`(?is)<(h[1-6]|p|li|blockquote|pre|td|th|figcaption)[^>]*>(.*?)</(h[1-6]|p|li|blockquote|pre|td|th|figcaption)>`)
	reBR          = regexp.MustCompile(`(?i)<br\s*/?>`)
	reMultiSpace  = regexp.MustCompile(`[ \t\f\v]+`)
	reMultiNL     = regexp.MustCompile(`\n{3,}`)
)

// stripNoiseTags 去掉与正文无关的区块（脚本/样式/导航/页脚/表单等）。
func stripNoiseTags(s string) string {
	s = reHTMLComment.ReplaceAllString(s, "")
	for _, tag := range []string{"script", "style", "noscript", "svg", "iframe", "form", "button", "nav", "header", "footer", "aside", "select", "textarea"} {
		re := regexp.MustCompile(`(?is)<` + tag + `\b[^>]*>.*?</` + tag + `>`)
		s = re.ReplaceAllString(s, "\n")
	}
	return s
}

func extractTitle(rawHTML string) string {
	if m := reOGTitle.FindStringSubmatch(rawHTML); m != nil {
		if t := cleanInline(m[1]); t != "" {
			return t
		}
	}
	if m := reTitle.FindStringSubmatch(rawHTML); m != nil {
		if t := cleanInline(m[1]); t != "" {
			return t
		}
	}
	if m := reH1.FindStringSubmatch(rawHTML); m != nil {
		return cleanInline(m[1])
	}
	return ""
}

// cleanInline 把一小段 HTML 压成一行纯文本。
func cleanInline(fragment string) string {
	s := reBR.ReplaceAllString(fragment, " ")
	s = reAnyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = reMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// linkify 把 <a> 转成「文字 (绝对URL)」，站内锚点/脚本链接只留文字。
func linkify(fragment, baseURL string) string {
	base, _ := url.Parse(baseURL)
	return reLink.ReplaceAllStringFunc(fragment, func(m string) string {
		parts := reLink.FindStringSubmatch(m)
		if len(parts) < 3 {
			return m
		}
		href := strings.TrimSpace(html.UnescapeString(parts[1]))
		text := cleanInline(parts[2])
		if text == "" {
			return ""
		}
		if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(strings.ToLower(href), "javascript:") {
			return text
		}
		if base != nil {
			if ref, err := url.Parse(href); err == nil {
				href = base.ResolveReference(ref).String()
			}
		}
		if href == text || len([]rune(text)) < 2 {
			return text
		}
		return text + " (" + href + ")"
	})
}

// blocksToText 把块级元素转成带结构的文本行（标题/列表/引用保留标记）。
func blocksToText(fragment, baseURL string) string {
	var lines []string
	for _, m := range reBlock.FindAllStringSubmatch(fragment, -1) {
		tag := strings.ToLower(m[1])
		inner := linkify(m[2], baseURL)
		var text string
		if tag == "pre" {
			text = strings.TrimSpace(html.UnescapeString(reAnyTag.ReplaceAllString(inner, "")))
		} else {
			// 块内嵌套块（li 里有 p 等）先压平，避免重复收录在外层。
			text = cleanInline(inner)
		}
		if text == "" {
			continue
		}
		switch {
		case strings.HasPrefix(tag, "h"):
			lines = append(lines, "\n"+strings.Repeat("#", int(tag[1]-'0'))+" "+text+"\n")
		case tag == "li":
			lines = append(lines, "- "+text)
		case tag == "blockquote":
			lines = append(lines, "> "+text)
		default:
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n")
}

// wholeText 兜底：整页去标签按行收文本。
func wholeText(fragment, baseURL string) string {
	s := linkify(fragment, baseURL)
	s = reBR.ReplaceAllString(s, "\n")
	s = regexp.MustCompile(`(?i)</(p|div|section|article|main|li|tr|h[1-6]|blockquote|pre)>`).ReplaceAllString(s, "\n")
	s = reAnyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(reMultiSpace.ReplaceAllString(line, " "))
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

var boilerplateLine = regexp.MustCompile(`(?i)^(copyright|©|版权所有|备案|京icp|沪icp|粤icp|cookie|隐私政策|用户协议|关于我们|联系我们|分享到|扫码|关注公众号|下载app|登录|注册|首页)$`)

// tidyContent 去重、去样板行、压空行。
func tidyContent(s string) string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			out = append(out, "")
			continue
		}
		key := strings.TrimLeft(trimmed, "#-> ")
		if boilerplateLine.MatchString(key) {
			continue
		}
		// 长行去重（同一段落被 article 与 body 双收时）；短行允许重复（列表项）。
		if len([]rune(key)) >= 30 {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, trimmed)
	}
	return strings.TrimSpace(reMultiNL.ReplaceAllString(strings.Join(out, "\n"), "\n\n"))
}

// extractReadable 返回 (标题, 正文)。优先 article/main 区块里最长
// 的那块；不够长则全页块级提取；再不够整页文本兜底。
func extractReadable(rawHTML, baseURL string) (string, string) {
	title := extractTitle(rawHTML)
	cleaned := stripNoiseTags(rawHTML)

	best := ""
	for _, tag := range []string{"article", "main"} {
		re := regexp.MustCompile(`(?is)<` + tag + `\b[^>]*>(.*?)</` + tag + `>`)
		for _, m := range re.FindAllStringSubmatch(cleaned, -1) {
			text := tidyContent(blocksToText(m[1], baseURL))
			if len([]rune(text)) > len([]rune(best)) {
				best = text
			}
		}
	}
	if len([]rune(best)) >= 200 {
		return title, best
	}
	if text := tidyContent(blocksToText(cleaned, baseURL)); len([]rune(text)) > len([]rune(best)) {
		best = text
	}
	if len([]rune(best)) >= 200 {
		return title, best
	}
	if text := tidyContent(wholeText(cleaned, baseURL)); len([]rune(text)) > len([]rune(best)) {
		best = text
	}
	return title, best
}

// ---- SSRF 守卫（与 core localtools 同口径的 app 侧副本：core 版未导出） ----

const ssrfDialTimeout = 3 * time.Second

func ssrfGuardTransport(allowPrivate bool) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if allowPrivate {
		return tr
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("SSRF 守卫：无法解析地址 %q", addr)
		}
		dialer := &net.Dialer{Timeout: ssrfDialTimeout}
		if ip := net.ParseIP(host); ip != nil {
			if !isPublicIP(ip) {
				return nil, fmt.Errorf("SSRF 守卫：拒绝访问私网/环回/链路本地地址 %s", host)
			}
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, fmt.Errorf("SSRF 守卫：域名 %q 无法解析", host)
		}
		for _, ip := range ips {
			if !isPublicIP(ip.IP) {
				return nil, fmt.Errorf("SSRF 守卫：拒绝访问私网/环回/链路本地地址 %s（%s）", ip.IP, host)
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, fmt.Errorf("SSRF 守卫：连接 %s 失败: %w", addr, lastErr)
	}
	return tr
}

func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		switch {
		case ip4[0] == 0:
			return false
		case ip4[0] == 100 && ip4[1]&0xc0 == 64: // CGNAT
			return false
		case ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 2: // TEST-NET-1
			return false
		case ip4[0] == 198 && ip4[1] == 51 && ip4[2] == 100: // TEST-NET-2
			return false
		case ip4[0] == 203 && ip4[1] == 0 && ip4[2] == 113: // TEST-NET-3
			return false
		case ip4[0] >= 240:
			return false
		}
		return true
	}
	if ip6 := ip.To16(); ip6 != nil && bytes.HasPrefix(ip6, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff}) {
		return isPublicIP(net.IP(ip6[12:]))
	}
	return true
}
