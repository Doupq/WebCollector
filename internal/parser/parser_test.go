package parser

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseHTML(t *testing.T) {
	html := `
	<!DOCTYPE html>
	<html>
	<head>
		<title>日语听力练习</title>
		<meta name="description" content="日语听力测试页面">
		<script>var test = "ignore";</script>
	</head>
	<body>
		<h1>第一课：日语听力</h1>
		<p>これは日本語のテストです。</p>

		<a href="/lesson/1">第一课</a>
		<a href="https://example.com/about">关于我们</a>
		<a href="javascript:void(0)">无效链接</a>

		<img src="/images/lesson.jpg">
		<img src="https://example.com/images/test.png">

		<audio controls src="/audio/test.mp3"></audio>

		<audio controls>
			<source src="/audio/test2.mp3" type="audio/mpeg">
		</audio>

		<style>.hidden { display: none; }</style>
	</body>
	</html>
	`

	baseURL := "https://example.com/course/index.html"

	result, err := ParseHTML(html, baseURL)
	if err != nil {
		t.Fatalf("解析 HTML 失败: %v", err)
	}

	if result.Title != "日语听力练习" {
		t.Errorf("标题错误: %s", result.Title)
	}

	if result.Description != "日语听力测试页面" {
		t.Errorf("描述错误: %s", result.Description)
	}

	expectedText := "# 第一课：日语听力\n\nこれは日本語のテストです。"

	if result.Text != expectedText {
		t.Errorf("正文错误: %s", result.Text)
	}

	expectedLinks := []string{
		"https://example.com/lesson/1",
		"https://example.com/about",
	}

	if !reflect.DeepEqual(result.Links, expectedLinks) {
		t.Errorf("链接错误: %#v", result.Links)
	}

	expectedImages := []string{
		"https://example.com/images/lesson.jpg",
		"https://example.com/images/test.png",
	}

	if !reflect.DeepEqual(result.Images, expectedImages) {
		t.Errorf("图片错误: %#v", result.Images)
	}

	expectedAudios := []string{
		"https://example.com/audio/test.mp3",
		"https://example.com/audio/test2.mp3",
	}

	if !reflect.DeepEqual(result.Audios, expectedAudios) {
		t.Errorf("音频错误: %#v", result.Audios)
	}

	if result.URL != baseURL {
		t.Errorf("网页地址错误: %s", result.URL)
	}
}

func TestResolveURL(t *testing.T) {
	baseURL := "https://example.com/lesson/index.html"

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "相对路径",
			raw:  "audio/test.mp3",
			want: "https://example.com/lesson/audio/test.mp3",
		},
		{
			name: "根目录路径",
			raw:  "/audio/test.mp3",
			want: "https://example.com/audio/test.mp3",
		},
		{
			name: "完整地址",
			raw:  "https://cdn.example.com/test.mp3",
			want: "https://cdn.example.com/test.mp3",
		},
		{
			name: "JavaScript 地址",
			raw:  "javascript:void(0)",
			want: "",
		},
		{
			name: "空地址",
			raw:  "",
			want: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := resolveURL(baseURL, test.raw)

			if got != test.want {
				t.Errorf("结果错误: got=%q want=%q", got, test.want)
			}
		})
	}
}

func TestParseHTMLLazyResources(t *testing.T) {
	html := `
	<html>
	<head><title>懒加载测试</title></head>
	<body>
		<img data-src="/images/lazy1.jpg">
		<img data-original="/images/lazy2.jpg">
		<img data-lazy-src="/images/lazy3.jpg">
		<img data-url="/images/lazy4.jpg">

		<img srcset="/images/small.jpg 480w, /images/large.jpg 1200w">

		<picture>
			<source srcset="/images/picture.webp 1x, /images/picture2.webp 2x">
		</picture>

		<audio data-src="/audio/lazy1.mp3"></audio>
		<audio>
			<source data-src="/audio/lazy2.mp3">
		</audio>
	</body>
	</html>
	`

	baseURL := "https://example.com/course/index.html"

	result, err := ParseHTML(html, baseURL)
	if err != nil {
		t.Fatalf("解析 HTML 失败: %v", err)
	}

	expectedImages := []string{
		"https://example.com/images/lazy1.jpg",
		"https://example.com/images/lazy2.jpg",
		"https://example.com/images/lazy3.jpg",
		"https://example.com/images/lazy4.jpg",
		"https://example.com/images/small.jpg",
		"https://example.com/images/large.jpg",
		"https://example.com/images/picture.webp",
		"https://example.com/images/picture2.webp",
	}

	if !reflect.DeepEqual(result.Images, expectedImages) {
		t.Errorf("懒加载图片提取错误:\n实际: %#v\n预期: %#v",
			result.Images, expectedImages)
	}

	expectedAudios := []string{
		"https://example.com/audio/lazy1.mp3",
		"https://example.com/audio/lazy2.mp3",
	}

	if !reflect.DeepEqual(result.Audios, expectedAudios) {
		t.Errorf("懒加载音频提取错误:\n实际: %#v\n预期: %#v",
			result.Audios, expectedAudios)
	}
}


func TestParseHTMLCSSBackgroundImages(t *testing.T) {
	html := `
	<html>
	<head>
		<style>
			.hero { background-image: url("/images/hero.jpg"); }
			.card { background: url('/images/card.png') center / cover; }
			.banner { background-image: url(../images/banner.webp); }
			.invalid { background-image: url("javascript:void(0)"); }
		</style>
	</head>
	<body>
		<div style="background-image: url('/images/inline-single.jpg')"></div>
		<div style='background: url("/images/inline-double.png") no-repeat'></div>
		<div style="background-image: url(../images/inline-plain.webp)"></div>
		<div style="background-image: url('/images/hero.jpg')"></div>
	</body>
	</html>
	`

	baseURL := "https://example.com/course/index.html"
	result, err := ParseHTML(html, baseURL)
	if err != nil {
		t.Fatalf("解析 HTML 失败: %v", err)
	}

	expectedImages := []string{
		"https://example.com/images/inline-single.jpg",
		"https://example.com/images/inline-double.png",
		"https://example.com/images/inline-plain.webp",
		"https://example.com/images/hero.jpg",
		"https://example.com/images/card.png",
		"https://example.com/images/banner.webp",
	}

	if !reflect.DeepEqual(result.Images, expectedImages) {
		t.Errorf("CSS 背景图片提取错误:\n实际: %#v\n预期: %#v",
			result.Images, expectedImages)
	}
}


func TestParseHTMLMetaPreviewImages(t *testing.T) {
	html := `
	<html>
	<head>
		<meta property="og:image" content="/images/og-cover.jpg">
		<meta property="og:image:url" content="https://cdn.example.com/og-preview.png">
		<meta name="twitter:image" content="../images/twitter-card.webp">
		<meta property="OG:IMAGE" content="/images/og-cover.jpg">
		<meta property="og:image" content="javascript:void(0)">
		<meta name="twitter:image">
	</head>
	<body></body>
	</html>
	`

	baseURL := "https://example.com/course/index.html"
	result, err := ParseHTML(html, baseURL)
	if err != nil {
		t.Fatalf("解析 HTML 失败: %v", err)
	}

	expectedImages := []string{
		"https://example.com/images/og-cover.jpg",
		"https://cdn.example.com/og-preview.png",
		"https://example.com/images/twitter-card.webp",
	}

	if !reflect.DeepEqual(result.Images, expectedImages) {
		t.Errorf("Meta 预览图片提取错误:\n实际: %#v\n预期: %#v",
			result.Images, expectedImages)
	}
}


func TestParseHTMLPreloadedResources(t *testing.T) {
	html := `
	<html>
	<head>
		<link rel="preload" as="image" href="/images/preload-cover.jpg">
		<link rel="preload" as="audio" href="../audio/preload.mp3">
		<link rel="prefetch" as="image" href="https://cdn.example.com/next.webp">
		<link rel="prefetch" as="audio" href="/audio/next.ogg">
		<link rel="preload" as="image" href="/images/preload-cover.jpg">
		<link rel="preload" as="font" href="/fonts/site.woff2">
		<link rel="stylesheet" href="/css/site.css">
		<link rel="preload" as="image" imagesrcset="/images/retina-1x.jpg 1x, /images/retina-2x.jpg 2x">
		<link rel="preload" as="script" href="/js/app.js">
	</head>
	<body></body>
	</html>
	`

	baseURL := "https://example.com/course/index.html"
	result, err := ParseHTML(html, baseURL)
	if err != nil {
		t.Fatalf("解析 HTML 失败: %v", err)
	}

	expectedImages := []string{
		"https://example.com/images/preload-cover.jpg",
		"https://cdn.example.com/next.webp",
		"https://example.com/images/retina-1x.jpg",
		"https://example.com/images/retina-2x.jpg",
	}
	if !reflect.DeepEqual(result.Images, expectedImages) {
		t.Errorf("预加载图片提取错误:\n实际: %#v\n预期: %#v",
			result.Images, expectedImages)
	}

	expectedAudios := []string{
		"https://example.com/audio/preload.mp3",
		"https://example.com/audio/next.ogg",
	}
	if !reflect.DeepEqual(result.Audios, expectedAudios) {
		t.Errorf("预加载音频提取错误:\n实际: %#v\n预期: %#v",
			result.Audios, expectedAudios)
	}
}


func TestParseHTMLEmbeddedAudioURLs(t *testing.T) {
	html := `
	<html>
	<head>
		<meta property="og:audio" content="/media/meta-audio.mp3">
		<script>
			window.playerConfig = {
			"audioUrl": "https:\/\/cdn.example.com\/tracks\/lesson.mp3?token=abc\u0026format=mp3",
				"fallback": "/media/fallback.ogg"
			};
		</script>
		<script type="application/ld+json">
			{"@context":"https://schema.org","url":"https://example.com/lesson","contentUrl":"https://cdn.example.com/structured/audio.m4a"}
		</script>
	</head>
	<body>
		<div data-audio-src="/media/data-track.wav"></div>
		<div data-track="https://cdn.example.com/tracks/track.opus"></div>
	</body>
	</html>`

	result, err := ParseHTML(html, "https://example.com/lesson")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	expected := []string{
		"https://cdn.example.com/tracks/lesson.mp3?token=abc&format=mp3",
		"https://example.com/media/fallback.ogg",
		"https://cdn.example.com/structured/audio.m4a",
		"https://example.com/media/meta-audio.mp3",
		"https://example.com/media/data-track.wav",
		"https://cdn.example.com/tracks/track.opus",
	}
	if !reflect.DeepEqual(result.Audios, expected) {
		t.Fatalf("embedded audio URLs mismatch:\n got: %#v\nwant: %#v", result.Audios, expected)
	}
}

func TestParseHTMLPrefersMainContentAndPreservesStructure(t *testing.T) {
	html := `
	<html><body>
		<header><p>Header navigation should be removed</p></header>
		<nav><a href="/menu">Menu</a></nav>
		<main>
			<h1>Japanese lesson</h1>
			<p>First paragraph.</p>
			<h2>Greetings</h2>
			<ul><li>おはようございます。</li><li>こんにちは。</li></ul>
			<footer><p>Footer should be removed</p></footer>
		</main>
		<aside><p>Sidebar should be removed</p></aside>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/lesson")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, unwanted := range []string{"Header navigation", "Menu", "Footer should", "Sidebar should"} {
		if strings.Contains(result.Text, unwanted) {
			t.Errorf("main text contains unwanted content %q: %s", unwanted, result.Text)
		}
	}
	for _, expected := range []string{"# Japanese lesson", "First paragraph.", "## Greetings", "- おはようございます。", "- こんにちは。"} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("main text does not contain %q: %s", expected, result.Text)
		}
	}
}


func TestParseHTMLRemovesPlayerControlLabels(t *testing.T) {
	html := `
	<html><body><main>
		<h1>Japanese greetings</h1>
		<ul>
			<li><button>Play from sentence1</button> おはようございます。 Good morning.</li>
			<li>Play from sentence2 こんにちは。 Hello.</li>
			<li>Please play from sentence1 when ready.</li>
		</ul>
	</main></body></html>`

	result, err := ParseHTML(html, "https://example.com/lesson")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	expected := "# Japanese greetings\n\n- おはようございます。 Good morning.\n\n- こんにちは。 Hello.\n\n- Please play from sentence1 when ready."
	if result.Text != expected {
		t.Fatalf("player labels were not cleaned correctly:\n got: %q\nwant: %q", result.Text, expected)
	}
}


func TestParseHTMLDetectsCommonArticleContainers(t *testing.T) {
	html := `
	<html><body>
		<div class="site-header"><p>Site header should be removed.</p></div>
		<div class="primary-navigation"><p>Navigation should be removed.</p></div>
		<div class="layout">
			<aside class="sidebar"><p>Sidebar recommendations should be removed.</p></aside>
			<div class="entry-content">
				<h1>Article title</h1>
				<p>This is the first article paragraph with useful information.</p>
				<h2>Details</h2>
				<p>This is the second paragraph.</p>
				<ul><li>First item</li><li>Second item</li></ul>
			</div>
			<div class="related-posts"><p>Related content should be removed.</p></div>
		</div>
		<div class="site-footer"><p>Footer should be removed.</p></div>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, unwanted := range []string{"Site header", "Navigation should", "Sidebar recommendations", "Related content", "Footer should"} {
		if strings.Contains(result.Text, unwanted) {
			t.Errorf("main text contains boilerplate %q: %s", unwanted, result.Text)
		}
	}
	for _, expected := range []string{"# Article title", "first article paragraph", "## Details", "- First item", "- Second item"} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("main text does not contain %q: %s", expected, result.Text)
		}
	}
}

func TestParseHTMLDoesNotDuplicateParagraphsInsideListItems(t *testing.T) {
	html := `
	<html><body><main>
		<h1>Lesson</h1>
		<ul><li><p>First list paragraph.</p></li><li><p>Second list paragraph.</p></li></ul>
	</main></body></html>`

	result, err := ParseHTML(html, "https://example.com/lesson")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	if strings.Count(result.Text, "First list paragraph.") != 1 || strings.Count(result.Text, "Second list paragraph.") != 1 {
		t.Fatalf("list paragraphs were duplicated: %s", result.Text)
	}
}


func TestParseHTMLExpandedLazyImagesAndFiltersTrackingPixels(t *testing.T) {
	html := `
	<html>
	<head>
		<meta property="og:image" content="/images/preview.jpg">
		<meta property="og:image" content="/images/tracking-beacon.gif">
		<style>
			.hero { background-image: url("/images/hero-background.webp"); }
			.tracker { background-image: url("/images/spacer.gif"); }
		</style>
	</head>
	<body>
		<img data-lazy="/images/lazy-legacy.jpg">
		<img data-actualsrc="/images/actual.jpg">
		<img data-defer-src="/images/deferred.jpg">
		<img data-lazy-srcset="/images/lazy-small.jpg 1x, /images/lazy-large.jpg 2x">
		<img data-original-srcset="/images/original-small.jpg 480w, /images/original-large.jpg 1200w">
		<img src="/images/one-pixel.gif" width="1" height="1">
		<img src="/images/tracking-pixel.gif">
		<img src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==">
		<img src="/images/portrait-strip.jpg" width="1" height="80">
	</body>
	</html>`

	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	want := []string{
		"https://example.com/images/lazy-legacy.jpg",
		"https://example.com/images/actual.jpg",
		"https://example.com/images/deferred.jpg",
		"https://example.com/images/lazy-small.jpg",
		"https://example.com/images/lazy-large.jpg",
		"https://example.com/images/original-small.jpg",
		"https://example.com/images/original-large.jpg",
		"https://example.com/images/portrait-strip.jpg",
		"https://example.com/images/preview.jpg",
		"https://example.com/images/hero-background.webp",
	}
	if !reflect.DeepEqual(result.Images, want) {
		t.Fatalf("expanded lazy image extraction mismatch:\n got: %#v\nwant: %#v", result.Images, want)
	}
}


func TestParseHTMLExtractsLinkedOriginalImages(t *testing.T) {
	html := `<html><body>
		<a href="img/001.jpg"><img src="thumb/001.jpg" alt="Photo 1"></a>
		<a href="/gallery/002.webp?size=large"><img data-src="/thumb/002.webp" alt="Photo 2"></a>
		<a href="/about">About</a>
	</body></html>`
	result, err := ParseHTML(html, "https://example.com/gallery/index.html")
	if err != nil { t.Fatalf("ParseHTML() error = %v", err) }
	want := []string{
		"https://example.com/gallery/img/001.jpg",
		"https://example.com/gallery/002.webp?size=large",
		"https://example.com/gallery/thumb/001.jpg",
		"https://example.com/thumb/002.webp",
	}
	if !reflect.DeepEqual(result.Images, want) {
		t.Fatalf("linked original image extraction mismatch:\\n got: %#v\\nwant: %#v", result.Images, want)
	}
}

func TestParseHTMLFiltersPlaceholderImagesButKeepsRealLazyImage(t *testing.T) {
	html := `<html><body>
		<img src="/placeholder.jpg" data-src="/photos/real-photo.jpg">
		<img src="/images/placeholder-small.png">
		<img src="/images/content.jpg">
		<a href="/placeholder.jpg">Placeholder link</a>
	</body></html>`
	result, err := ParseHTML(html, "https://example.com/gallery/index.html")
	if err != nil { t.Fatalf("ParseHTML() error = %v", err) }
	want := []string{
		"https://example.com/photos/real-photo.jpg",
		"https://example.com/images/content.jpg",
	}
	if !reflect.DeepEqual(result.Images, want) {
		t.Fatalf("placeholder filtering mismatch:\\n got: %#v\\nwant: %#v", result.Images, want)
	}
}

func TestParseHTMLCommaSeparatedAudioPlayerSources(t *testing.T) {
	html := `
	<html><head>
		<script>
			window.playerConfig = {
				"audio": "/audio/three.mp3,/audio/four.mp3"
			};
		</script>
	</head><body>
		<div data-audio="/audio/one.mp3,/audio/two.mp3"></div>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/player/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	want := []string{
		"https://example.com/audio/three.mp3",
		"https://example.com/audio/four.mp3",
		"https://example.com/audio/one.mp3",
		"https://example.com/audio/two.mp3",
	}
	if !reflect.DeepEqual(result.Audios, want) {
		t.Fatalf("comma-separated audio sources mismatch:\\n got: %#v\\nwant: %#v", result.Audios, want)
	}
	for _, audioURL := range result.Audios {
		if strings.Contains(audioURL, ",") {
			t.Errorf("audio URL contains an unparsed list separator: %q", audioURL)
		}
	}
}

func TestParseHTMLExpandedAudioAttributesAndPlayerConfig(t *testing.T) {
	html := `
	<html><head>
		<script>
			window.player = {
				"audioUrl": "/stream/lesson/123",
				playerSrc: "https://cdn.example.com/player/stream?id=abc"
			};
		</script>
	</head><body>
		<div data-src="/media/lazy-track.mp3"></div>
		<div data-lazy-src="../audio/lazy-voice.ogg"></div>
		<div data-audio-file="/api/audio/episode/456"></div>
		<div data-voice-src="https://cdn.example.com/voice/789"></div>
		<div data-src="/images/cover.jpg"></div>
		<audio><source type="audio/mpeg" src="/api/audio/main-track"></audio>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/course/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	want := []string{
		"https://example.com/stream/lesson/123",
		"https://cdn.example.com/player/stream?id=abc",
		"https://example.com/media/lazy-track.mp3",
		"https://example.com/audio/lazy-voice.ogg",
		"https://example.com/api/audio/episode/456",
		"https://cdn.example.com/voice/789",
		"https://example.com/api/audio/main-track",
	}
	if !reflect.DeepEqual(result.Audios, want) {
		t.Fatalf("expanded audio extraction mismatch:\\n got: %#v\\nwant: %#v", result.Audios, want)
	}
}


func TestParseHTMLFiltersBareAudioExtensionHost(t *testing.T) {
	html := `<html><head>
		<meta property="og:audio" content="http://media.wav">
		<script>
			window.playerConfig = {
				"audio": "http://media.wav,/audio/valid.mp3"
			};
		</script>
	</head><body>
		<div data-audio="http://media.wav,/audio/track.mp3"></div>
		<audio src="http://media.wav"></audio>
		<audio src="/api/audio/stream"></audio>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/player/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	want := []string{
		"https://example.com/audio/valid.mp3",
		"https://example.com/audio/track.mp3",
		"https://example.com/api/audio/stream",
	}
	if !reflect.DeepEqual(result.Audios, want) {
		t.Fatalf("bare audio-extension host filtering mismatch:\\n got: %#v\\nwant: %#v", result.Audios, want)
	}
}

func TestParseHTMLDeduplicatesResourceURLsWithDifferentFragments(t *testing.T) {
	html := `<html><body>
		<img src="/images/photo.jpg#preview">
		<img src="/images/photo.jpg#full">
		<img src="/images/photo.jpg?size=large#preview">
		<audio src="/audio/lesson.mp3#t=10"></audio>
		<audio><source src="/audio/lesson.mp3#t=30"></audio>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/course/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	wantImages := []string{
		"https://example.com/images/photo.jpg",
		"https://example.com/images/photo.jpg?size=large",
	}
	if !reflect.DeepEqual(result.Images, wantImages) {
		t.Fatalf("fragment image deduplication mismatch:\n got: %#v\nwant: %#v", result.Images, wantImages)
	}

	wantAudios := []string{
		"https://example.com/audio/lesson.mp3",
	}
	if !reflect.DeepEqual(result.Audios, wantAudios) {
		t.Fatalf("fragment audio deduplication mismatch:\n got: %#v\nwant: %#v", result.Audios, wantAudios)
	}
}

func TestParseHTMLRespectsBaseHrefForLinksAndMedia(t *testing.T) {
	html := `<html><head>
		<base href="https://cdn.example.com/course/assets/">
		<title>Base URL test</title>
	</head><body>
		<a href="../lesson/1">Lesson</a>
		<img src="images/cover.jpg">
		<img data-src="/shared/logo.png">
		<audio src="audio/lesson.mp3"></audio>
	</body></html>`

	result, err := ParseHTML(html, "https://www.example.com/pages/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	if result.URL != "https://www.example.com/pages/index.html" {
		t.Fatalf("original page URL changed: %q", result.URL)
	}
	wantLinks := []string{"https://cdn.example.com/course/lesson/1"}
	if !reflect.DeepEqual(result.Links, wantLinks) {
		t.Fatalf("base href link resolution mismatch:\n got: %#v\nwant: %#v", result.Links, wantLinks)
	}
	wantImages := []string{
		"https://cdn.example.com/course/assets/images/cover.jpg",
		"https://cdn.example.com/shared/logo.png",
	}
	if !reflect.DeepEqual(result.Images, wantImages) {
		t.Fatalf("base href image resolution mismatch:\n got: %#v\nwant: %#v", result.Images, wantImages)
	}
	wantAudios := []string{"https://cdn.example.com/course/assets/audio/lesson.mp3"}
	if !reflect.DeepEqual(result.Audios, wantAudios) {
		t.Fatalf("base href audio resolution mismatch:\n got: %#v\nwant: %#v", result.Audios, wantAudios)
	}
}

func TestParseHTMLIgnoresUnsupportedBaseHref(t *testing.T) {
	html := `<html><head><base href="javascript:void(0)"></head><body>
		<img src="/images/cover.jpg">
	</body></html>`
	result, err := ParseHTML(html, "https://example.com/page/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	want := []string{"https://example.com/images/cover.jpg"}
	if !reflect.DeepEqual(result.Images, want) {
		t.Fatalf("unsupported base href should fall back to page URL:\n got: %#v\nwant: %#v", result.Images, want)
	}
}

func TestParseHTMLSrcsetWithDataURLDoesNotCreateSpuriousCandidates(t *testing.T) {
	html := `<html><body>
		<img srcset="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw== 1x, /images/real-photo.jpg 2x">
		<img srcset="/images/first.jpg 1x, /images/second.jpg 2x">
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/gallery/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	want := []string{
		"https://example.com/images/real-photo.jpg",
		"https://example.com/images/first.jpg",
		"https://example.com/images/second.jpg",
	}
	if !reflect.DeepEqual(result.Images, want) {
		t.Fatalf("srcset data URL parsing mismatch:\\n got: %#v\\nwant: %#v", result.Images, want)
	}
	for _, imageURL := range result.Images {
		if strings.Contains(imageURL, "R0lGOD") || strings.Contains(imageURL, "base64") {
			t.Errorf("data URL payload was incorrectly treated as a remote image: %q", imageURL)
		}
	}
}


func TestParseHTMLSrcsetWithCommaContainingSVGDataURL(t *testing.T) {
	html := `<html><body>
		<img srcset="data:image/svg+xml,%3Csvg%20viewBox%3D%220%2C0%2C1%2C1%22%3E%3C%2Fsvg%3E 1x, /images/real-photo.jpg 2x">
		<img srcset="/images/first.jpg 400w, /images/second.jpg 800w">
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/gallery/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	want := []string{
		"https://example.com/images/real-photo.jpg",
		"https://example.com/images/first.jpg",
		"https://example.com/images/second.jpg",
	}
	if !reflect.DeepEqual(result.Images, want) {
		t.Fatalf("comma-containing SVG data URL srcset parsing mismatch:\\n got: %#v\\nwant: %#v", result.Images, want)
	}
	for _, imageURL := range result.Images {
		if strings.Contains(imageURL, "data:") || strings.Contains(imageURL, "viewBox") {
			t.Errorf("SVG data URL payload was incorrectly treated as a remote image: %q", imageURL)
		}
	}
}
