package parser

import (
	"strings"
	"testing"
)

func TestParseHTMLPreservesArticleStructures(t *testing.T) {
	html := `
<html><body>
	<nav><p>Navigation noise must disappear.</p></nav>
	<main>
		<h1>Structured article</h1>
		<p>Introductory paragraph.</p>
		<ol start="3">
			<li>First ordered item
				<ul><li>Nested bullet</li></ul>
			</li>
			<li>Second ordered item</li>
		</ol>
		<table>
			<thead><tr><th>Name</th><th>Value</th></tr></thead>
			<tbody><tr><td>Alpha</td><td>One</td></tr></tbody>
		</table>
		<pre><code class="language-go">func main() {
    println("hello")
}</code></pre>
		<button>Play audio</button>
	</main>
	<footer><p>Footer noise must disappear.</p></footer>
</body></html>
`

	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, unwanted := range []string{"Navigation noise", "Footer noise", "Play audio"} {
		if strings.Contains(result.Text, unwanted) {
			t.Errorf("article text contains boilerplate %q: %s", unwanted, result.Text)
		}
	}
	for _, expected := range []string{
		"# Structured article",
		"3. First ordered item",
		"  - Nested bullet",
		"4. Second ordered item",
		"| Name | Value |",
		"| --- | --- |",
		"| Alpha | One |",
		"~~~go",
		"println(\"hello\")",
		"~~~",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("article text does not contain %q: %s", expected, result.Text)
		}
	}
}

func TestParseHTMLKeepsImageAndAudioExtractionWithArticleCleanup(t *testing.T) {
	html := `
<html><body><main>
	<h1>Media article</h1>
	<p>Article paragraph.</p>
	<img src="/images/figure.jpg" alt="Figure">
	<audio src="/audio/lesson.mp3"></audio>
	<div class="player-controls"><button>Play</button></div>
</main></body></html>
`
	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	if len(result.Images) != 1 || result.Images[0] != "https://example.com/images/figure.jpg" {
		t.Fatalf("image extraction changed: %#v", result.Images)
	}
	if len(result.Audios) != 1 || result.Audios[0] != "https://example.com/audio/lesson.mp3" {
		t.Fatalf("audio extraction changed: %#v", result.Audios)
	}
	if strings.Contains(result.Text, "Play") {
		t.Fatalf("player controls leaked into article text: %s", result.Text)
	}
}
