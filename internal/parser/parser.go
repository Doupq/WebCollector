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
func ParseHTML(document string, pageURL string) (*PageData, error) {
	return ParseHTMLReader(strings.NewReader(document), pageURL)
}

// ParseHTMLReader 从 Reader 解析 HTML 文档。
func ParseHTMLReader(r io.Reader, pageURL string) (*PageData, error) {
	doc, err := goquery.NewDocumentFromReader(r)
	if err != nil {
		return nil, err
	}

	result := &PageData{
		URL: pageURL, Links: []string{}, Images: []string{}, Audios: []string{},
	}
	result.Title = strings.TrimSpace(doc.Find("title").First().Text())
	result.Description, _ = doc.Find(`meta[name="description"]`).First().Attr("content")
	result.Description = strings.TrimSpace(result.Description)

	// 在移除脚本节点前扫描内嵌脚本，提取其中明确声明的音频 URL。
	doc.Find("script").Each(func(_ int, s *goquery.Selection) {
		addEmbeddedAudioURLs(&result.Audios, pageURL, s.Text())
	})

	// 收集内联 CSS，避免移除 style 节点后丢失背景图片。
	var cssContents []string
	doc.Find("[style]").Each(func(_ int, s *goquery.Selection) {
		if value, exists := s.Attr("style"); exists {
			cssContents = append(cssContents, value)
		}
	})
	doc.Find("style").Each(func(_ int, s *goquery.Selection) {
		cssContents = append(cssContents, s.Text())
	})

	// 提取链接、图片及音频资源。
	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		if href, exists := s.Attr("href"); exists {
			if absolute := resolveURL(pageURL, href); absolute != "" {
				result.Links = appendUnique(result.Links, absolute)
			}
		}
	})

	doc.Find("img, picture source").Each(func(_ int, s *goquery.Selection) {
		for _, attr := range resourceAttributes {
			if value, exists := s.Attr(attr); exists {
				addResourceURLs(&result.Images, pageURL, value)
			}
		}
		for _, attr := range []string{"srcset", "data-srcset"} {
			if value, exists := s.Attr(attr); exists {
				addSrcsetURLs(&result.Images, pageURL, value)
			}
		}
	})

	doc.Find("meta").Each(func(_ int, s *goquery.Selection) {
		property, _ := s.Attr("property")
		name, _ := s.Attr("name")
		key := strings.ToLower(strings.TrimSpace(property))
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(name))
		}
		switch key {
		case "og:image", "og:image:url", "twitter:image":
			if value, exists := s.Attr("content"); exists {
				addResourceURLs(&result.Images, pageURL, value)
			}
		case "og:audio", "og:audio:secure_url", "twitter:player:stream":
			if value, exists := s.Attr("content"); exists {
				addResourceURLs(&result.Audios, pageURL, value)
			}
		}
	})

	doc.Find("link[rel]").Each(func(_ int, s *goquery.Selection) {
		rel, _ := s.Attr("rel")
		as, _ := s.Attr("as")
		href, _ := s.Attr("href")
		tokens := strings.Fields(strings.ToLower(rel))
		if !containsString(tokens, "preload") && !containsString(tokens, "prefetch") {
			return
		}
		switch strings.ToLower(strings.TrimSpace(as)) {
		case "image":
			addResourceURLs(&result.Images, pageURL, href)
			if value, exists := s.Attr("imagesrcset"); exists {
				addSrcsetURLs(&result.Images, pageURL, value)
			}
		case "audio":
			addResourceURLs(&result.Audios, pageURL, href)
		}
	})

	// 兼容常见播放器自定义属性，例如 data-audio、data-audio-src。
	doc.Find("*").Each(func(_ int, s *goquery.Selection) {
		for _, attr := range audioAttributes {
			if value, exists := s.Attr(attr); exists {
				addAudioAttributeURLs(&result.Audios, pageURL, value)
			}
		}
	})
	doc.Find("audio, audio source, source[type^='audio/']").Each(func(_ int, s *goquery.Selection) {
		for _, attr := range resourceAttributes {
			if value, exists := s.Attr(attr); exists {
				addResourceURLs(&result.Audios, pageURL, value)
			}
		}
	})

	for _, css := range cssContents {
		addCSSURLs(&result.Images, pageURL, css)
	}

	// 正文提取前移除脚本、导航、页脚、侧栏及常见弹窗。
	doc.Find("script, style, noscript, template, nav, footer, header, aside, [role='navigation'], [role='contentinfo'], [aria-hidden='true'], .navbar, .navigation, .menu, .sidebar, .footer, .header, .cookie-banner, .modal, .popup").Remove()
	result.Text = extractMainText(doc)

	return result, nil
}

var resourceAttributes = []string{
	"src", "data-src", "data-original", "data-lazy-src", "data-url", "data-original-src",
}

var audioAttributes = []string{
	"data-audio", "data-audio-src", "data-audio-url", "data-mp3",
	"data-sound", "data-sound-src", "data-track", "data-track-url",
	"audio", "audio-src", "audio-url",
}

var audioURLPattern = regexp.MustCompile(`(?i)(?:https?:)?//[^"'\s<>]*?\.(?:mp3|m4a|m4b|aac|wav|ogg|oga|opus|flac)(?:\?[^"'\s<>]*)?|(?:\.\.?/|/)?[^"'\s<>]*?\.(?:mp3|m4a|m4b|aac|wav|ogg|oga|opus|flac)(?:\?[^"'\s<>]*)?`)

func addEmbeddedAudioURLs(items *[]string, baseURL, source string) {
	source = strings.NewReplacer(
		"\\/", "/", "\\u0026", "&", "\\u003d", "=",
		"\\u002F", "/", "&amp;", "&", "\\u0026", "&",
	).Replace(source)
	for _, candidate := range audioURLPattern.FindAllString(source, -1) {
		candidate = strings.TrimRight(candidate, ".,;:)]}")
		candidate = strings.Trim(candidate, "`")
		addResourceURLs(items, baseURL, candidate)
	}
}

func addAudioAttributeURLs(items *[]string, baseURL, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	if strings.Contains(value, ".") || strings.HasPrefix(value, "//") {
		addEmbeddedAudioURLs(items, baseURL, value)
	}
}

func extractMainText(doc *goquery.Document) string {
	root := doc.Find("article").First()
	if root.Length() == 0 {
		root = doc.Find("main").First()
	}
	if root.Length() == 0 {
		root = doc.Find("[role='main']").First()
	}
	if root.Length() == 0 {
		root = doc.Find("body").First()
	}
	if root.Length() == 0 {
		return ""
	}

	var lines []string
	root.Find("h1, h2, h3, h4, h5, h6, p, li, blockquote, pre").Each(func(_ int, s *goquery.Selection) {
		// 忽略被更深层语义块包含的块，避免重复输出嵌套文本。
		tag := goquery.NodeName(s)
		if tag == "li" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		text := normalizeText(s.Text())
		if text == "" {
			return
		}
		switch tag {
		case "h1":
			text = "# " + text
		case "h2":
			text = "## " + text
		case "h3":
			text = "### " + text
		case "h4", "h5", "h6":
			text = "#### " + text
		case "li":
			text = "- " + text
		case "blockquote":
			text = "> " + text
		}
		lines = append(lines, text)
	})
	if len(lines) > 0 {
		return strings.Join(lines, "\n\n")
	}
	return normalizeText(root.Text())
}

func addResourceURLs(items *[]string, baseURL, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	if absolute := resolveURL(baseURL, rawURL); absolute != "" {
		*items = appendUnique(*items, absolute)
	}
}

var cssURLPattern = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)]*))\s*\)`)

func addCSSURLs(items *[]string, baseURL, css string) {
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

func addSrcsetURLs(items *[]string, baseURL, srcset string) {
	for _, candidate := range strings.Split(srcset, ",") {
		fields := strings.Fields(strings.TrimSpace(candidate))
		if len(fields) > 0 {
			addResourceURLs(items, baseURL, fields[0])
		}
	}
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

var playerControlLabelPattern = regexp.MustCompile(`(?i)^play\s+from\s+sentence\s*\d+\s*`)

func normalizeText(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	value = playerControlLabelPattern.ReplaceAllString(value, "")
	return strings.TrimSpace(value)
}

func resolveURL(baseURL, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	ref, err := url.Parse(rawURL)
	if err != nil || (ref.Scheme != "" && ref.Scheme != "http" && ref.Scheme != "https") {
		return ""
	}
	if baseURL == "" {
		if ref.IsAbs() {
			return ref.String()
		}
		return ""
	}
	base, err := url.Parse(baseURL)
	if err != nil || !base.IsAbs() || (base.Scheme != "http" && base.Scheme != "https") {
		return ""
	}
	resolved := base.ResolveReference(ref)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}
	return resolved.String()
}

func appendUnique(items []string, value string) []string {
	for _, item := range items {
		if item == value {
			return items
		}
	}
	return append(items, value)
}

