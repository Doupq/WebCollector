package parser

import (
	"reflect"
	"testing"
)

func TestParseHTMLFiltersTrackingAndPlaceholderImageVariants(t *testing.T) {
	html := `<html><head>
		<meta property="og:image" content="/images/pixel.svg">
		<meta property="og:image" content="/images/beacon.avif">
		<meta property="og:image" content="/images/tracking">
		<meta property="og:image" content="/images/placeholder.svg">
		<meta property="og:image" content="/images/placeholder-small.bmp">
		<meta property="og:image" content="/images/pixel-art.svg">
		<meta property="og:image" content="/images/content.svg">
	</head><body></body></html>`

	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	want := []string{
		"https://example.com/images/pixel-art.svg",
		"https://example.com/images/content.svg",
	}
	if !reflect.DeepEqual(result.Images, want) {
		t.Fatalf("tracking/placeholder image filtering mismatch:\n got: %#v\nwant: %#v", result.Images, want)
	}
}


func TestParseHTMLDeduplicatesEquivalentMediaURLsAcrossSources(t *testing.T) {
	html := \`<html><head>
		<meta property="og:image" content="https://CDN.EXAMPLE.com:443/images/photo.jpg#meta">
		<meta property="og:audio" content="https://MEDIA.EXAMPLE.com:443/audio/lesson.mp3#meta">
	</head><body>
		<a href="https://cdn.example.com/images/photo.jpg#link">Original image</a>
		<img src="https://cdn.example.com:443/images/photo.jpg#thumbnail">
		<img srcset="https://CDN.EXAMPLE.COM/images/photo.jpg 2x">
		<div style="background-image: url('https://cdn.example.com/images/photo.jpg#background')"></div>
		<audio src="https://media.example.com/audio/lesson.mp3#player"></audio>
		<div data-audio="https://MEDIA.EXAMPLE.COM:443/audio/lesson.mp3#config"></div>
	</body></html>\`

	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	wantImages := []string{"https://cdn.example.com/images/photo.jpg"}
	if !reflect.DeepEqual(result.Images, wantImages) {
		t.Fatalf("equivalent image URLs were not deduplicated:\\n got: %#v\\nwant: %#v", result.Images, wantImages)
	}

	wantAudios := []string{"https://media.example.com/audio/lesson.mp3"}
	if !reflect.DeepEqual(result.Audios, wantAudios) {
		t.Fatalf("equivalent audio URLs were not deduplicated:\\n got: %#v\\nwant: %#v", result.Audios, wantAudios)
	}
}

func TestParseHTMLMediaURLNormalizationPreservesMeaningfulDifferences(t *testing.T) {
	html := \`<html><body>
		<img src="https://CDN.EXAMPLE.com:443/images/photo.jpg?size=small#preview">
		<img src="https://cdn.example.com/images/photo.jpg?size=large#full">
		<img src="https://cdn.example.com/images/Photo.jpg?size=small">
		<audio src="http://MEDIA.EXAMPLE.com:80/audio/lesson.mp3?quality=low"></audio>
		<audio src="http://media.example.com/audio/lesson.mp3?quality=high"></audio>
	</body></html>\`

	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	wantImages := []string{
		"https://cdn.example.com/images/photo.jpg?size=small",
		"https://cdn.example.com/images/photo.jpg?size=large",
		"https://cdn.example.com/images/Photo.jpg?size=small",
	}
	if !reflect.DeepEqual(result.Images, wantImages) {
		t.Fatalf("meaningful image URL differences were lost:\\n got: %#v\\nwant: %#v", result.Images, wantImages)
	}

	wantAudios := []string{
		"http://media.example.com/audio/lesson.mp3?quality=low",
		"http://media.example.com/audio/lesson.mp3?quality=high",
	}
	if !reflect.DeepEqual(result.Audios, wantAudios) {
		t.Fatalf("meaningful audio URL differences were lost:\\n got: %#v\\nwant: %#v", result.Audios, wantAudios)
	}
}

func TestParseHTMLRejectsUnsupportedMediaURLSchemes(t *testing.T) {
	html := \`<html><body>
		<img src="javascript:alert(1)">
		<img src="data:image/png;base64,AAAA">
		<img src="blob:https://example.com/123">
		<audio src="javascript:alert(1)"></audio>
		<audio src="data:audio/mpeg;base64,AAAA"></audio>
		<div data-audio="blob:https://example.com/track"></div>
		<img src="https://example.com/images/valid.jpg">
		<audio src="https://example.com/audio/valid.mp3"></audio>
	</body></html>\`

	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	wantImages := []string{"https://example.com/images/valid.jpg"}
	if !reflect.DeepEqual(result.Images, wantImages) {
		t.Fatalf("unsupported image URL schemes were not rejected:\\n got: %#v\\nwant: %#v", result.Images, wantImages)
	}

	wantAudios := []string{"https://example.com/audio/valid.mp3"}
	if !reflect.DeepEqual(result.Audios, wantAudios) {
		t.Fatalf("unsupported audio URL schemes were not rejected:\\n got: %#v\\nwant: %#v", result.Audios, wantAudios)
	}
}
