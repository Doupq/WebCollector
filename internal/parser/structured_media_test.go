package parser

import (
	"reflect"
	"testing"
)

func TestParseHTMLExtractsStructuredJSONLDMedia(t *testing.T) {
	html := `<html><head>
	<script type="application/ld+json">
	{
		"@context": "https://schema.org",
		"@type": "Article",
		"headline": "A Japanese lesson",
		"image": {"@type": "ImageObject", "url": "/images/structured-cover.jpg", "caption": "Lesson cover"},
		"audio": {"@type": "AudioObject", "contentUrl": "/audio/structured-lesson.mp3", "name": "Lesson audio"},
		"video": {"@type": "VideoObject", "contentUrl": "/video/lesson.mp4", "thumbnailUrl": "/images/video-thumbnail.webp"}
	}
	</script>
	</head><body></body></html>`

	result, err := ParseHTML(html, "https://example.com/course/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	wantImages := []string{
		"https://example.com/images/structured-cover.jpg",
		"https://example.com/images/video-thumbnail.webp",
	}
	if !reflect.DeepEqual(result.Images, wantImages) {
		t.Fatalf("JSON-LD image extraction mismatch:\n got: %#v\nwant: %#v", result.Images, wantImages)
	}
	wantAudios := []string{"https://example.com/audio/structured-lesson.mp3"}
	if !reflect.DeepEqual(result.Audios, wantAudios) {
		t.Fatalf("JSON-LD audio extraction mismatch:\n got: %#v\nwant: %#v", result.Audios, wantAudios)
	}
}

func TestParseHTMLExtractsAdditionalImageAndAudioSources(t *testing.T) {
	html := `<html><head>
		<meta property="og:image:secure_url" content="/images/secure-cover.jpg">
		<meta itemprop="image" content="/images/schema-cover.png">
		<meta name="thumbnail" content="/images/thumbnail.webp">
		<link rel="image_src" href="/images/legacy-cover.jpg">
	</head><body>
		<video poster="/images/video-poster.jpg"></video>
		<embed type="audio/mpeg" src="/audio/embed-track.mp3">
		<object type="audio/ogg" data="/audio/object-track.ogg"></object>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/page/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	wantImages := []string{
		"https://example.com/images/secure-cover.jpg",
		"https://example.com/images/schema-cover.png",
		"https://example.com/images/thumbnail.webp",
		"https://example.com/images/legacy-cover.jpg",
		"https://example.com/images/video-poster.jpg",
	}
	if !reflect.DeepEqual(result.Images, wantImages) {
		t.Fatalf("additional image source extraction mismatch:\n got: %#v\nwant: %#v", result.Images, wantImages)
	}
	wantAudios := []string{
		"https://example.com/audio/embed-track.mp3",
		"https://example.com/audio/object-track.ogg",
	}
	if !reflect.DeepEqual(result.Audios, wantAudios) {
		t.Fatalf("additional audio source extraction mismatch:\n got: %#v\nwant: %#v", result.Audios, wantAudios)
	}
}
