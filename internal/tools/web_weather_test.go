package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const sampleArticleHTML = `<!DOCTYPE html><html><head><title>示例文章标题 - 某站</title>
<meta property="og:title" content="示例文章标题">
<script>var tracker=1;</script><style>.ad{}</style></head><body>
<header><nav><a href="/">首页</a><a href="/login">登录</a></nav></header>
<aside><p>侧边栏广告位，扫码关注公众号领取大礼包，内容与正文无关。</p></aside>
<article>
<h1>示例文章标题</h1>
<p>这是正文第一段，讲的是网页正文抓取为什么要做 readability 提取：整页噪声会淹没真正的内容，模型读起来费 token 还容易被导航文案带偏，所以要把正文单独拎出来。</p>
<p>第二段带一个<a href="/docs/guide">站内链接</a>和实体 &amp; 符号，验证链接补全与实体解码都正常工作，正文长度也要足够触发 article 优先路径。</p>
<h2>小节标题</h2>
<ul><li>要点一</li><li>要点二</li></ul>
<p>第三段收尾，再补足长度确保正文提取稳定命中，并确认页脚与侧边栏的样板文字不会混进结果里来干扰阅读与引用。</p>
</article>
<footer><p>版权所有 © 某站 备案号 xxx</p></footer>
</body></html>`

func TestWebFetchExtractsArticle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, sampleArticleHTML)
	}))
	defer srv.Close()

	tool := &WebFetchTool{AllowPrivateNetwork: true}
	out, err := tool.Execute(context.Background(), fmt.Sprintf(`{"url":%q}`, srv.URL+"/post"))
	if err != nil {
		t.Fatalf("web_fetch failed: %v", err)
	}
	for _, want := range []string{"标题：示例文章标题", "正文第一段", "## 小节标题", "- 要点一", srv.URL + "/docs/guide"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
	for _, banned := range []string{"tracker", "侧边栏广告", "版权所有", "登录"} {
		if strings.Contains(out, banned) {
			t.Errorf("output should not contain noise %q\n---\n%s", banned, out)
		}
	}
}

func TestWebFetchBlocksPrivateNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sampleArticleHTML)
	}))
	defer srv.Close()

	tool := &WebFetchTool{} // 默认 SSRF 守卫
	_, err := tool.Execute(context.Background(), fmt.Sprintf(`{"url":%q}`, srv.URL))
	if err == nil || !strings.Contains(err.Error(), "内网") {
		t.Fatalf("expected SSRF block with human error, got %v", err)
	}
}

func TestWebFetchHumanErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"hello":"world"}`)
		case "/empty":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><title>App</title></head><body><div id="root"></div><script>render()</script></body></html>`)
		}
	}))
	defer srv.Close()
	tool := &WebFetchTool{AllowPrivateNetwork: true}

	if _, err := tool.Execute(context.Background(), fmt.Sprintf(`{"url":%q}`, srv.URL+"/forbidden")); err == nil ||
		!strings.Contains(err.Error(), "反爬") {
		t.Errorf("403 should be human anti-bot error, got %v", err)
	}
	out, err := tool.Execute(context.Background(), fmt.Sprintf(`{"url":%q}`, srv.URL+"/json"))
	if err != nil || !strings.Contains(out, `"hello":"world"`) {
		t.Errorf("json passthrough failed: %q %v", out, err)
	}
	if _, err := tool.Execute(context.Background(), fmt.Sprintf(`{"url":%q}`, srv.URL+"/empty")); err == nil ||
		!strings.Contains(err.Error(), "JS 渲染") {
		t.Errorf("JS-only page should explain, got %v", err)
	}
	if _, err := tool.Execute(context.Background(), `{"url":"ftp://x"}`); err == nil {
		t.Error("non-http scheme should fail")
	}
}

func weatherTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") == "不存在的地方xyz" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		fmt.Fprint(w, `{"results":[{"name":"杭州","latitude":30.25,"longitude":120.16,"country":"中国","admin1":"浙江省","timezone":"Asia/Shanghai"}]}`)
	})
	mux.HandleFunc("/v1/forecast", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"timezone":"Asia/Shanghai",
		"current":{"time":"2026-12-31T10:30","temperature_2m":8.4,"relative_humidity_2m":62,"apparent_temperature":6.1,"is_day":1,"precipitation":0,"weather_code":2,"wind_speed_10m":12,"wind_direction_10m":45},
		"daily":{"time":["2026-12-31","2027-01-01"],"weather_code":[2,61],"temperature_2m_max":[12,10],"temperature_2m_min":[3,5],"precipitation_probability_max":[10,80],"sunrise":["2026-12-31T06:55","2027-01-01T06:56"],"sunset":["2026-12-31T17:12","2027-01-01T17:13"]}}`)
	})
	return httptest.NewServer(mux)
}

func TestWeatherStructured(t *testing.T) {
	srv := weatherTestServer(t)
	defer srv.Close()
	tool := &WeatherTool{GeocodeBase: srv.URL, ForecastBase: srv.URL}
	out, err := tool.Execute(context.Background(), `{"location":"杭州","days":2}`)
	if err != nil {
		t.Fatalf("weather failed: %v", err)
	}
	for _, want := range []string{"杭州（浙江省，中国）", "现在：多云，8°C", "体感 6°C", "东北风", "今天", "明天", "小雨", "降水概率 80%", "日出 06:55"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

func TestWeatherNotFoundHuman(t *testing.T) {
	srv := weatherTestServer(t)
	defer srv.Close()
	tool := &WeatherTool{GeocodeBase: srv.URL, ForecastBase: srv.URL}
	_, err := tool.Execute(context.Background(), `{"location":"不存在的地方xyz"}`)
	if err == nil || !strings.Contains(err.Error(), "换个写法") {
		t.Fatalf("expected human not-found, got %v", err)
	}
	if _, err := tool.Execute(context.Background(), `{"location":""}`); err == nil {
		t.Error("empty location should fail")
	}
}

func TestWeatherUpstreamDownHuman(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	tool := &WeatherTool{GeocodeBase: srv.URL, ForecastBase: srv.URL}
	_, err := tool.Execute(context.Background(), `{"location":"杭州"}`)
	if err == nil || !strings.Contains(err.Error(), "不要凭记忆编造") {
		t.Fatalf("expected human degrade, got %v", err)
	}
}
