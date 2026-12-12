package parser

import (
	"testing"
)

func TestParseHTMLExtractsImageAndAudioResourceContexts(t *testing.T) {
	html := `<!doctype html>
	<html><head><title>Media lesson</title></head><body>
	<article>
		<h1>Daily Japanese Greetings</h1>
		<figure class="lesson-figure">
			<a href="/images/greeting-original.jpg" title="Open original image">
				<img src="/images/greeting-thumb.jpg" alt="A student greeting a teacher" title="Greeting scene">
			</a>
			<figcaption>Greeting practice in a classroom.</figcaption>
		</figure>
		<div class="audio-player" data-title="Greeting audio">
			<h2>Listen to the greeting</h2>
			<audio src="/audio/greeting.mp3" title="Japanese greeting recording"></audio>
			<p>Listen to the pronunciation and repeat.</p>
		</div>
	</article>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/lesson/index.html")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}

	if len(result.ImageDetails) != 2 {
		t.Fatalf("ImageDetails length = %d, want 2: %#v", len(result.ImageDetails), result.ImageDetails)
	}
	original := result.ImageDetails[0]
	if original.URL != "https://example.com/images/greeting-original.jpg" ||
		original.Alt != "A student greeting a teacher" ||
		original.Caption != "Greeting practice in a classroom." ||
		original.Position != 1 {
		t.Errorf("linked original image context was not merged: %+v", original)
	}
	thumb := result.ImageDetails[1]
	if thumb.URL != "https://example.com/images/greeting-thumb.jpg" ||
		thumb.Alt != "A student greeting a teacher" ||
		thumb.Title != "Greeting scene" ||
		thumb.Name != "Greeting scene" ||
		thumb.Caption != "Greeting practice in a classroom." ||
		thumb.Area != "figure" ||
		thumb.Position != 2 {
		t.Errorf("thumbnail context was not extracted correctly: %+v", thumb)
	}

	if len(result.AudioDetails) != 1 {
		t.Fatalf("AudioDetails length = %d, want 1: %#v", len(result.AudioDetails), result.AudioDetails)
	}
	audio := result.AudioDetails[0]
	if audio.URL != "https://example.com/audio/greeting.mp3" ||
		audio.Name != "Greeting audio" ||
		audio.Title != "Japanese greeting recording" ||
		audio.Area != "audio-player" ||
		audio.Section != "Daily Japanese Greetings" ||
		audio.Position != 1 {
		t.Errorf("audio context was not extracted correctly: %+v", audio)
	}
	if audio.Context == "" {
		t.Error("audio context should include surrounding player text")
	}
}

func TestParseHTMLKeepsResourceContextsWhenMetadataIsMissing(t *testing.T) {
	html := `<html><body>
		<img src="/images/plain.jpg">
		<audio src="/audio/plain.mp3"></audio>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/page")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	if len(result.ImageDetails) != 1 || result.ImageDetails[0].URL != "https://example.com/images/plain.jpg" ||
		result.ImageDetails[0].Position != 1 {
		t.Errorf("plain image context fallback is incorrect: %#v", result.ImageDetails)
	}
	if len(result.AudioDetails) != 1 || result.AudioDetails[0].URL != "https://example.com/audio/plain.mp3" ||
		result.AudioDetails[0].Position != 1 {
		t.Errorf("plain audio context fallback is incorrect: %#v", result.AudioDetails)
	}
}

func TestParseHTMLMergesContextForRepeatedResourceURL(t *testing.T) {
	html := `<html><body>
		<figure><img src="/images/shared.jpg" alt="Shared image"><figcaption>First caption</figcaption></figure>
		<figure><img src="/images/shared.jpg" title="Shared image title"><figcaption>Second caption</figcaption></figure>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/page")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	if len(result.Images) != 1 || len(result.ImageDetails) != 1 {
		t.Fatalf("duplicate image should remain one resource: images=%#v details=%#v", result.Images, result.ImageDetails)
	}
	detail := result.ImageDetails[0]
	if detail.Alt != "Shared image" || detail.Title != "Shared image title" || detail.Caption == "" {
		t.Errorf("repeated resource context was not merged: %+v", detail)
	}
}


func TestParseHTMLExtractsTooltipDescriptionForGalleryImages(t *testing.T) {
	html := `<!doctype html><html><body>
		<div class="gallery-container">
			<a href="/img/001.jpg" class="gallery-item"><img src="/placeholder.jpg" data-src="/thumb/001.jpg" data-tippy-content="Young woman doing yoga outside"></a>
		</div>
	</body></html>`

	result, err := ParseHTML(html, "https://example.com/gallery/")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	if len(result.ImageDetails) != 2 {
		t.Fatalf("ImageDetails length = %d, want 2: %#v", len(result.ImageDetails), result.ImageDetails)
	}
	for _, detail := range result.ImageDetails {
		if detail.Description != "Young woman doing yoga outside" {
			t.Errorf("tooltip description was not associated with image %s: %+v", detail.URL, detail)
		}
	}
}
