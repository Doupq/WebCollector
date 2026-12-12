package parser

import "testing"

func TestParseHTMLAssociatesCSSAndSocialPreviewContext(t *testing.T) {
	html := `<html><head>
		<meta property="og:title" content="Shared article title">
		<meta property="og:description" content="Summary shown in social previews">
		<meta property="og:image:alt" content="Social preview cover">
		<meta property="og:image" content="/images/social-card.jpg">
	</head><body>
	<article>
		<h1>Article heading</h1>
		<section>
			<h2>First section</h2>
			<div style="background-image: url('/images/section-background.jpg')">Background content</div>
			<h2>Second section</h2>
			<figure>
				<img src="/images/section-photo.jpg" alt="Second section photo">
				<figcaption>Photo caption</figcaption>
			</figure>
		</section>
	</article>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/article/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	if len(result.ImageDetails) != 3 {
		t.Fatalf("ImageDetails length = %d, want 3: %#v", len(result.ImageDetails), result.ImageDetails)
	}
	details := make(map[string]ResourceContext, len(result.ImageDetails))
	for _, detail := range result.ImageDetails {
		details[detail.URL] = detail
	}
	social := details["https://example.com/images/social-card.jpg"]
	if social.Name != "Shared article title" ||
		social.Description != "Summary shown in social previews" ||
		social.Alt != "Social preview cover" ||
		social.Area != "meta" {
		t.Errorf("social preview context was not associated: %+v", social)
	}
	background := details["https://example.com/images/section-background.jpg"]
	if background.Area != "section" || background.Section != "First section" || background.Element != "div" {
		t.Errorf("CSS background context was not associated with its section: %+v", background)
	}
	photo := details["https://example.com/images/section-photo.jpg"]
	if photo.Caption != "Photo caption" || photo.Section != "Second section" || photo.Area != "figure" {
		t.Errorf("image context did not use the nearest section heading: %+v", photo)
	}
}
