package parser

import (
	"io"
	"net/url"
	"regexp"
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

	// 先收集 CSS，避免后续移除 style 节点时丢失背景图片地址。
	var cssContents []string
	doc.Find("[style]").Each(func(_ int, s *goquery.Selection) {
		if value, exists := s.Attr("style"); exists {
			cssContents = append(cssContents, value)
		}
	})
	doc.Find("style").Each(func(_ int, s *goquery.Selection) {
		cssContents = append(cssContents, s.Text())
	})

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

	// 提取普通图片、懒加载图片和 picture source。
	doc.Find("img, picture source").Each(func(_ int, s *goquery.Selection) {
		for _, attr := range resourceAttributes {
			if value, exists := s.Attr(attr); exists {
				addResourceURLs(&result.Images, pageURL, value)
			}
		}

		// srcset 和 data-srcset 可能包含多个候选图片地址。
		for _, attr := range []string{"srcset", "data-srcset"} {
			if value, exists := s.Attr(attr); exists {
				addSrcsetURLs(&result.Images, pageURL, value)
			}
		}
	})

	// 提取 Open Graph 和 Twitter Card 中声明的预览图片。
	doc.Find("meta").Each(func(_ int, s *goquery.Selection) {
		property, _ := s.Attr("property")
		name, _ := s.Attr("name")
		key := strings.ToLower(strings.TrimSpace(property))
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(name))
		}

		switch key {
		case "og:image", "og:image:url", "twitter:image":
			if content, exists := s.Attr("content"); exists {
				addResourceURLs(&result.Images, pageURL, content)
			}
		}
	})

	// 提取 preload 和 prefetch 声明的图片、音频资源。
	doc.Find("link[rel][href]").Each(func(_ int, s *goquery.Selection) {
		rel, _ := s.Attr("rel")
		as, _ := s.Attr("as")
		href, _ := s.Attr("href")

		relTokens := strings.Fields(strings.ToLower(rel))
		isPreload := containsString(relTokens, "preload")
		isPrefetch := containsString(relTokens, "prefetch")
		if !isPreload && !isPrefetch {
			return
		}

		switch strings.ToLower(strings.TrimSpace(as)) {
		case "image":
			addResourceURLs(&result.Images, pageURL, href)
			if srcset, exists := s.Attr("imagesrcset"); exists {
				addSrcsetURLs(&result.Images, pageURL, srcset)
			}
		case "audio":
			addResourceURLs(&result.Audios, pageURL, href)
		}
	})

	// 提取 CSS 内联样式和 style 标签中的背景图片。
	for _, css := range cssContents {
		addCSSURLs(&result.Images, pageURL, css)
	}

	// 提取 audio 和 audio source 中的普通及懒加载音频地址。
	doc.Find("audio, audio source").Each(func(_ int, s *goquery.Selection) {
		for _, attr := range resourceAttributes {
			if value, exists := s.Attr(attr); exists {
				addResourceURLs(&result.Audios, pageURL, value)
			}
		}
	})

	return result, nil
}

var resourceAttributes = []string{
	"src",
	"data-src",
	"data-original",
	"data-lazy-src",
	"data-url",
	"data-original-src",
}

// addResourceURLs 解析资源地址并添加到结果列表。
func addResourceURLs(items *[]string, baseURL string, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}

	if absolute := resolveURL(baseURL, rawURL); absolute != "" {
		*items = appendUnique(*items, absolute)
	}
}

var cssURLPattern = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)]*))\s*\)`)

// addCSSURLs 提取 CSS url(...) 中的资源地址。
func addCSSURLs(items *[]string, baseURL string, css string) {
	for _, match := range cssURLPattern.FindAllStringSubmatch(css, -1) {
		value := ""
		for _, group := range match[1:] {
			if group != "" {
				value = group
				break
			}
		}
		addResourceURLs(items, baseURL, strings.TrimSpace(value))
	}
}

// addSrcsetURLs 提取 srcset 中的多个图片地址。
func addSrcsetURLs(items *[]string, baseURL string, srcset string) {
	for _, candidate := range strings.Split(srcset, ",") {
		fields := strings.Fields(strings.TrimSpace(candidate))
		if len(fields) == 0 {
			continue
		}

		addResourceURLs(items, baseURL, fields[0])
	}
}

// containsString 判断字符串切片是否包含指定值。
func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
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
