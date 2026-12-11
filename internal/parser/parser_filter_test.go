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
