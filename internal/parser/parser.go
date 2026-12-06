package parser

import (
	"io"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// PageData 保存解析后的网页内容。
type PageData struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Text        string   `json:"text"`
	Links       []string `json:"links"`
	Images      []string `json:"images"`
	Audios      []string `json:"audios"`
}

// ParseHTML 解析 HTML 文档。
func ParseHTML(html string, pageURL string) (*PageData, error) {
	return ParseHTMLReader(strings.NewReader(html), pageURL)
}

// ParseHTMLReader 从 Reader 解析 HTML 文档。
func ParseHTMLReader(r io.Reader, pageURL string) (*PageData, error) {
	doc, err := goquery.NewDocumentFromReader(r)
	if err != nil {
		return nil, err
	}

	result := &PageData{
		URL:    pageURL,
		Links:  []string{},
		Images: []string{},
		Audios: []string{},
	}

	// 获取网页标题。
	result.Title = strings.TrimSpace(doc.Find("title").First().Text())

	// 获取网页描述。
	result.Description, _ = doc.Find(
		`meta[name="description"]`,
	).Attr("content")
	result.Description = strings.TrimSpace(result.Description)

	// 移除不需要参与正文提取的节点。
	doc.Find("script, style, noscript, template").Remove()

	// 获取网页正文。
	result.Text = normalizeText(doc.Find("body").Text())

	// 提取超链接。
	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		href, exists := s.Attr("href")
		if !exists {
			return
		}

		if absolute := resolveURL(pageURL, href); absolute != "" {
			result.Links = appendUnique(result.Links, absolute)
		}
	})

	// 提取图片地址。
	doc.Find("img[src]").Each(func(_ int, s *goquery.Selection) {
		src, exists := s.Attr("src")
		if !exists {
			return
		}

		if absolute := resolveURL(pageURL, src); absolute != "" {
			result.Images = appendUnique(result.Images, absolute)
		}
	})

	// 提取 audio 和 source 中的音频地址。
	doc.Find("audio[src], audio source[src]").Each(func(_ int, s *goquery.Selection) {
		src, exists := s.Attr("src")
		if !exists {
			return
		}

		if absolute := resolveURL(pageURL, src); absolute != "" {
			result.Audios = appendUnique(result.Audios, absolute)
		}
	})

	return result, nil
}

// normalizeText 统一正文中的空白字符。
func normalizeText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// resolveURL 将相对地址转换为绝对地址。
func resolveURL(baseURL string, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}

	ref, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}

	if ref.Scheme != "" &&
		ref.Scheme != "http" &&
		ref.Scheme != "https" {
		return ""
	}

	if baseURL == "" {
		if ref.IsAbs() {
			return ref.String()
		}
		return ""
	}

	base, err := url.Parse(baseURL)
	if err != nil || !base.IsAbs() ||
		(base.Scheme != "http" && base.Scheme != "https") {
		return ""
	}

	resolved := base.ResolveReference(ref)

	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}

	return resolved.String()
}

// appendUnique 添加不重复的地址。
func appendUnique(items []string, value string) []string {
	for _, item := range items {
		if item == value {
			return items
		}
	}

	return append(items, value)
}
