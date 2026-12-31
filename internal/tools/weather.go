package tools

// 天气速查工具 weather：Open-Meteo 免费数据源（无需 API Key），
// 地名 → 经纬度（geocoding）→ 当前天气 + 逐日预报，结构化返回。
// 与 search 的分工：天气是结构化数据，不要用搜索引擎摘要猜温度；
// 资讯/新闻类速查仍走 search。失败一律人话降级（换地名写法 /
// 改用 search），绝不编造天气。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flint-way/core/tool"
)

// WeatherTool 查询某地当前天气与未来几天预报。
type WeatherTool struct {
	// 以下仅测试注入：覆盖数据源地址/HTTP 客户端。
	GeocodeBase  string
	ForecastBase string
	HTTPClient   *http.Client
}

func (t *WeatherTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *WeatherTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name: "weather",
		Description: "查天气：输入城市/地名，返回当前温度、体感、湿度、风、天气状况与未来几天预报（Open-Meteo 免费数据源，无需 Key）。" +
			"用户问天气、温度、会不会下雨、穿什么、出行天气时必须用本工具，不要用 search 摘要猜，也不要凭记忆编造。" +
			"地名尽量具体（同名城市带省份/国家，如「苏州」或「Cambridge, UK」）；查不到时工具会提示换写法。资讯/新闻速查不走本工具，用 search。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"location": map[string]any{
					"type":        "string",
					"description": "城市或地名，如 杭州、北京、Tokyo、New York",
				},
				"days": map[string]any{
					"type":        "integer",
					"description": "预报天数（含今天），默认 3，最大 7",
				},
			},
			"required": []string{"location"},
		},
	}
}

type geoResult struct {
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Country   string  `json:"country"`
	Admin1    string  `json:"admin1"`
	Timezone  string  `json:"timezone"`
}

func (t *WeatherTool) client() *http.Client {
	if t.HTTPClient != nil {
		return t.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (t *WeatherTool) getJSON(ctx context.Context, rawURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Flintway/1.0 (+https://github.com/flint-way/app)")
	resp, err := t.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(body, dst)
}

func (t *WeatherTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Location string `json:"location"`
		Days     int    `json:"days"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", fmt.Errorf("参数解析失败: %w", err)
	}
	location := strings.TrimSpace(args.Location)
	if location == "" {
		return "", fmt.Errorf("location 不能为空（查哪个城市的天气？）")
	}
	days := args.Days
	if days <= 0 {
		days = 3
	}
	if days > 7 {
		days = 7
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	geoBase := t.GeocodeBase
	if geoBase == "" {
		geoBase = "https://geocoding-api.open-meteo.com"
	}
	geoURL := geoBase + "/v1/search?count=5&language=zh&format=json&name=" + url.QueryEscape(location)
	var geo struct {
		Results []geoResult `json:"results"`
	}
	if err := t.getJSON(reqCtx, geoURL, &geo); err != nil {
		return "", fmt.Errorf("天气服务暂时连不上（地名解析失败：%v）。可以稍后重试，或改用 search 搜「%s 天气」看摘要，不要凭记忆编造天气", err, location)
	}
	if len(geo.Results) == 0 {
		return "", fmt.Errorf("没找到叫「%s」的地方。换个写法试试：只写城市名（如「杭州」），同名城市带上省份/国家（如「Cambridge, UK」）；实在不行改用 search 搜「%s 天气」", location, location)
	}
	place := geo.Results[0]
	for _, r := range geo.Results {
		if strings.EqualFold(r.Name, location) {
			place = r
			break
		}
	}

	fcBase := t.ForecastBase
	if fcBase == "" {
		fcBase = "https://api.open-meteo.com"
	}
	q := url.Values{}
	q.Set("latitude", fmt.Sprintf("%.4f", place.Latitude))
	q.Set("longitude", fmt.Sprintf("%.4f", place.Longitude))
	q.Set("current", "temperature_2m,relative_humidity_2m,apparent_temperature,is_day,precipitation,weather_code,wind_speed_10m,wind_direction_10m")
	q.Set("daily", "weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max,sunrise,sunset")
	q.Set("timezone", "auto")
	q.Set("forecast_days", fmt.Sprintf("%d", days))
	var fc struct {
		Timezone string `json:"timezone"`
		Current  struct {
			Time          string  `json:"time"`
			Temperature   float64 `json:"temperature_2m"`
			Humidity      float64 `json:"relative_humidity_2m"`
			ApparentTemp  float64 `json:"apparent_temperature"`
			IsDay         int     `json:"is_day"`
			Precipitation float64 `json:"precipitation"`
			WeatherCode   int     `json:"weather_code"`
			WindSpeed     float64 `json:"wind_speed_10m"`
			WindDirection float64 `json:"wind_direction_10m"`
		} `json:"current"`
		Daily struct {
			Time       []string   `json:"time"`
			Code       []int      `json:"weather_code"`
			TempMax    []float64  `json:"temperature_2m_max"`
			TempMin    []float64  `json:"temperature_2m_min"`
			PrecipProb []*float64 `json:"precipitation_probability_max"`
			Sunrise    []string   `json:"sunrise"`
			Sunset     []string   `json:"sunset"`
		} `json:"daily"`
	}
	if err := t.getJSON(reqCtx, fcBase+"/v1/forecast?"+q.Encode(), &fc); err != nil {
		return "", fmt.Errorf("天气服务暂时连不上（预报获取失败：%v）。可以稍后重试，或改用 search 搜「%s 天气」看摘要，不要凭记忆编造天气", err, location)
	}

	where := place.Name
	if place.Admin1 != "" && place.Admin1 != place.Name {
		where += "（" + place.Admin1
		if place.Country != "" {
			where += "，" + place.Country
		}
		where += "）"
	} else if place.Country != "" {
		where += "（" + place.Country + "）"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s 天气（数据源 Open-Meteo，当地时间 %s，时区 %s）：\n", where, fc.Current.Time, fc.Timezone)
	fmt.Fprintf(&b, "现在：%s，%.0f°C（体感 %.0f°C），湿度 %.0f%%，%s风 %.0f km/h",
		wmoDesc(fc.Current.WeatherCode), fc.Current.Temperature, fc.Current.ApparentTemp,
		fc.Current.Humidity, windCompass(fc.Current.WindDirection), fc.Current.WindSpeed)
	if fc.Current.Precipitation > 0 {
		fmt.Fprintf(&b, "，正在降水 %.1f mm", fc.Current.Precipitation)
	}
	b.WriteString("\n预报：\n")
	for i, date := range fc.Daily.Time {
		label := date
		if d, err := time.Parse("2006-01-02", date); err == nil {
			weekday := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}[int(d.Weekday())]
			switch i {
			case 0:
				label = fmt.Sprintf("%s 今天 %s", date, weekday)
			case 1:
				label = fmt.Sprintf("%s 明天 %s", date, weekday)
			default:
				label = fmt.Sprintf("%s %s", date, weekday)
			}
		}
		line := "  " + label + "："
		if i < len(fc.Daily.Code) {
			line += wmoDesc(fc.Daily.Code[i])
		}
		if i < len(fc.Daily.TempMin) && i < len(fc.Daily.TempMax) {
			line += fmt.Sprintf("，%.0f~%.0f°C", fc.Daily.TempMin[i], fc.Daily.TempMax[i])
		}
		if i < len(fc.Daily.PrecipProb) && fc.Daily.PrecipProb[i] != nil {
			line += fmt.Sprintf("，降水概率 %.0f%%", *fc.Daily.PrecipProb[i])
		}
		if i < len(fc.Daily.Sunrise) && i < len(fc.Daily.Sunset) {
			line += fmt.Sprintf("，日出 %s 日落 %s", clockPart(fc.Daily.Sunrise[i]), clockPart(fc.Daily.Sunset[i]))
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("回答用户时用自然语言转述即可，带上温度范围与降水概率；不要编造数据源之外的细节。")
	return b.String(), nil
}

func clockPart(iso string) string {
	if i := strings.Index(iso, "T"); i >= 0 && len(iso) >= i+6 {
		return iso[i+1 : i+6]
	}
	return iso
}

func windCompass(deg float64) string {
	dirs := []string{"北", "东北", "东", "东南", "南", "西南", "西", "西北"}
	idx := int(math.Round(math.Mod(deg, 360)/45)) % 8
	if idx < 0 {
		idx += 8
	}
	return dirs[idx]
}

// wmoDesc 把 WMO 天气代码翻译成人话。
func wmoDesc(code int) string {
	switch code {
	case 0:
		return "晴"
	case 1:
		return "基本晴"
	case 2:
		return "多云"
	case 3:
		return "阴"
	case 45, 48:
		return "雾"
	case 51, 53, 55:
		return "毛毛雨"
	case 56, 57:
		return "冻毛毛雨"
	case 61:
		return "小雨"
	case 63:
		return "中雨"
	case 65:
		return "大雨"
	case 66, 67:
		return "冻雨"
	case 71:
		return "小雪"
	case 73:
		return "中雪"
	case 75:
		return "大雪"
	case 77:
		return "雪粒"
	case 80, 81, 82:
		return "阵雨"
	case 85, 86:
		return "阵雪"
	case 95:
		return "雷阵雨"
	case 96, 99:
		return "雷阵雨伴冰雹"
	default:
		return fmt.Sprintf("天气代码 %d", code)
	}
}
