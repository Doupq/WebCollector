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

func TestParseHTMLKeepsArticleHeaderAndDoesNotDuplicateBlockquote(t *testing.T) {
	html := `
<html><body>
	<header class="site-header"><p>Site navigation header noise.</p></header>
	<article>
		<header class="header">
			<h1>Article title in header</h1>
			<p>By Example Author</p>
		</header>
		<p>Opening paragraph.</p>
		<blockquote><p>A quoted paragraph that should appear once.</p></blockquote>
	</article>
	<footer class="site-footer"><p>Site footer noise.</p></footer>
</body></html>
`
	result, err := ParseHTML(html, "https://example.com/article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{"# Article title in header", "By Example Author", "> A quoted paragraph that should appear once."} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("article text does not contain %q: %s", expected, result.Text)
		}
	}
	if strings.Contains(result.Text, "Site navigation header noise") || strings.Contains(result.Text, "Site footer noise") {
		t.Errorf("site header/footer leaked into article text: %s", result.Text)
	}
	if got := strings.Count(result.Text, "A quoted paragraph that should appear once."); got != 1 {
		t.Errorf("blockquote text appeared %d times, want 1: %s", got, result.Text)
	}
}


func TestParseHTMLRecognizesGenericArticleContainers(t *testing.T) {
	tests := []struct {
		name string
		html string
		want string
	}{
		{
			name: "post body class",
			html: `<html><body>
<header><p>Global header noise.</p></header>
<div class="post-body">
  <header class="article-header"><h1>Post body title</h1></header>
  <p>The main article paragraph in a generic container.</p>
  <h2>Details</h2><p>Additional article details.</p>
</div>
<aside><p>Sidebar recommendations noise.</p></aside>
<footer><p>Global footer noise.</p></footer>
</body></html>`,
			want: "# Post body title",
		},
		{
			name: "prose class",
			html: `<html><body>
<div class="prose">
  <h1>Documentation title</h1>
  <p>Documentation content in a prose container.</p>
  <ol><li>First step</li><li>Second step</li></ol>
</div>
</body></html>`,
			want: "# Documentation title",
		},
		{
			name: "articleBody itemprop",
			html: `<html><body>
<div itemprop="articleBody">
  <h1>Structured data article</h1>
  <p>Content marked with articleBody itemprop.</p>
</div>
</body></html>`,
			want: "# Structured data article",
		},
		{
			name: "prose class preserves article header and footer",
			html: `<html><body>
<header><p>Global header noise.</p></header>
<div class="prose">
  <header class="header"><h1>Prose article title</h1><p>By Prose Author</p></header>
  <p>Prose article body content.</p>
  <footer class="footer"><p>Updated by Prose Editor.</p></footer>
</div>
<footer><p>Global footer noise.</p></footer>
</body></html>`,
			want: "# Prose article title",
		},
		{
			name: "markdown body preserves article header and footer",
			html: `<html><body>
<header><p>Global header noise.</p></header>
<div class="markdown-body">
  <header class="header"><h1>Markdown article title</h1><p>By Markdown Author</p></header>
  <p>Markdown article body content.</p>
  <footer class="footer"><p>Updated by Markdown Editor.</p></footer>
</div>
<footer><p>Global footer noise.</p></footer>
</body></html>`,
			want: "# Markdown article title",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseHTML(tt.html, "https://example.com/page")
			if err != nil {
				t.Fatalf("ParseHTML() error = %v", err)
			}
			if !strings.Contains(result.Text, tt.want) {
				t.Errorf("article text does not contain %q: %s", tt.want, result.Text)
			}
			if strings.Contains(tt.name, "preserves article header and footer") {
				for _, expected := range []string{"By Prose Author", "Updated by Prose Editor."} {
					if strings.Contains(tt.name, "markdown body") {
						expected = strings.ReplaceAll(expected, "Prose", "Markdown")
					}
					if !strings.Contains(result.Text, expected) {
						t.Errorf("article header/footer text does not contain %q: %s", expected, result.Text)
					}
				}
			}
			if strings.Contains(result.Text, "Global header noise") ||
				strings.Contains(result.Text, "Sidebar recommendations noise") ||
				strings.Contains(result.Text, "Global footer noise") {
				t.Errorf("boilerplate leaked into article text: %s", result.Text)
			}
		})
	}
}
