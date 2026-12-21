package parser

import (
	"fmt"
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


func TestParseHTMLExtractsDifferentPublicArticleLayouts(t *testing.T) {
	tests := []struct {
		name     string
		html     string
		expected []string
		unwanted []string
	}{
		{
			name: "news article",
			html: `<html><body>
<header><p>Global news navigation.</p></header>
<article>
  <header class="article-header"><h1>City announces new transport plan</h1><p>By Jane Reporter</p><p>Published December 20</p></header>
  <p>The city announced a transport plan covering several districts and new public routes.</p>
  <h2>What changes</h2><p>The plan adds more frequent service during the morning commute.</p>
  <div class="advertisement"><p>Sponsored advertisement content.</p></div>
  <section class="related-posts"><p>Related stories should not be included.</p></section>
</article>
<footer><p>Global news footer.</p></footer>
</body></html>`,
			expected: []string{"# City announces new transport plan", "By Jane Reporter", "Published December 20", "## What changes", "more frequent service"},
			unwanted: []string{"Global news navigation", "Global news footer", "Sponsored advertisement", "Related stories"},
		},
		{
			name: "personal blog",
			html: `<html><body>
<div class="site-header"><p>Blog navigation noise.</p></div>
<div class="entry-content">
  <h1>A weekend in the mountains</h1>
  <p>This travel journal describes a quiet weekend and the route we followed.</p>
  <h2>Our packing list</h2>
  <ul><li>Water and snacks</li><li>Warm clothes</li></ul>
  <blockquote><p>Take only memories, leave only footprints.</p></blockquote>
</div>
<div class="comments"><p>Reader comments should not be included.</p></div>
<div class="site-footer"><p>Blog footer noise.</p></div>
</body></html>`,
			expected: []string{"# A weekend in the mountains", "## Our packing list", "- Water and snacks", "- Warm clothes", "> Take only memories"},
			unwanted: []string{"Blog navigation noise", "Reader comments", "Blog footer noise"},
		},
		{
			name: "technical documentation",
			html: `<html><body>
<div class="markdown-body">
  <h1>Configure the client</h1>
  <p>Install the package before creating a client instance.</p>
  <pre><code class="language-bash">npm install example-client</code></pre>
  <h2>Configuration options</h2>
  <table><thead><tr><th>Option</th><th>Default</th></tr></thead><tbody><tr><td>timeout</td><td>30</td></tr></tbody></table>
  <ol><li>Create a client</li><li>Send your first request</li></ol>
</div>
<nav><p>Documentation navigation noise.</p></nav>
<aside class="sidebar"><p>API sidebar noise.</p></aside>
</body></html>`,
			expected: []string{"# Configure the client", "~~~bash", "npm install example-client", "## Configuration options", "| Option | Default |", "| timeout | 30 |", "1. Create a client", "2. Send your first request"},
			unwanted: []string{"Documentation navigation noise", "API sidebar noise"},
		},
		{
			name: "step by step tutorial",
			html: `<html><body>
<main>
  <h1>Build a small garden bed</h1>
  <p>Follow these steps to prepare a simple raised garden bed.</p>
  <ol>
    <li>Choose a sunny location<ul><li>Check sunlight</li><li>Keep access to water</li></ul></li>
    <li>Prepare the soil</li>
  </ol>
  <p><button>Print this tutorial</button></p>
  <div class="recommendations"><p>Recommended products are not part of the tutorial.</p></div>
  <footer><p>Site footer should be removed.</p></footer>
</main>
</body></html>`,
			expected: []string{"# Build a small garden bed", "1. Choose a sunny location", "  - Check sunlight", "  - Keep access to water", "2. Prepare the soil", "prepare a simple raised garden bed"},
			unwanted: []string{"Print this tutorial", "Recommended products", "Site footer"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseHTML(tt.html, "https://example.com/public-article")
			if err != nil {
				t.Fatalf("ParseHTML() error = %v", err)
			}
			for _, expected := range tt.expected {
				if !strings.Contains(result.Text, expected) {
					t.Errorf("article text does not contain %q:\\n%s", expected, result.Text)
				}
			}
			for _, unwanted := range tt.unwanted {
				if strings.Contains(result.Text, unwanted) {
					t.Errorf("article text contains unwanted content %q:\\n%s", unwanted, result.Text)
				}
			}
		})
	}
}

func TestParseHTMLFiltersCommonPublishingBoilerplateLabels(t *testing.T) {
	html := `<html><body>
<article>
  <h1>How public websites publish articles</h1>
  <p>Some publishers describe advertisement policies and newsletter products in the article itself.</p>
  <p>This paragraph explains how to identify reliable information and compare sources.</p>
  <div class="ad-slot"><p>Ad slot noise.</p></div>
  <div id="sponsored-content"><p>Sponsored content noise.</p></div>
  <aside class="newsletter-signup"><p>Newsletter signup noise.</p></aside>
  <div class="promo-card"><p>Promotional offer noise.</p></div>
  <div class="paywall-metered"><p>Subscribe to continue noise.</p></div>
  <div data-testid="related-content"><p>Related articles noise.</p></div>
  <div aria-label="Advertisement"><p>Advertisement widget noise.</p></div>
  <div class="disqus-thread"><p>Comment platform noise.</p></div>
  <div class="taboola-recommendations"><p>Recommendation widget noise.</p></div>
</article>
</body></html>`
	result, err := ParseHTML(html, "https://example.com/publishing")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{
		"# How public websites publish articles",
		"advertisement policies and newsletter products",
		"identify reliable information and compare sources",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("article text does not contain %q:\\n%s", expected, result.Text)
		}
	}
	for _, unwanted := range []string{
		"Ad slot noise",
		"Sponsored content noise",
		"Newsletter signup noise",
		"Promotional offer noise",
		"Subscribe to continue noise",
		"Related articles noise",
		"Advertisement widget noise",
		"Comment platform noise",
		"Recommendation widget noise",
	} {
		if strings.Contains(result.Text, unwanted) {
			t.Errorf("article text contains boilerplate %q:\\n%s", unwanted, result.Text)
		}
	}
}

func TestParseHTMLDoesNotTreatBoilerplateSubstringsAsLabels(t *testing.T) {
	html := `<html><body><article>
<h1>Advertisement technology history</h1>
<p>The addressable advertising market changed over time.</p>
<p>Readers can subscribe to the publication for more reporting.</p>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/history")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{
		"# Advertisement technology history",
		"addressable advertising market",
		"subscribe to the publication",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("legitimate article text %q was removed:\\n%s", expected, result.Text)
		}
	}
}

func TestParseHTMLRemovesInlineHiddenContent(t *testing.T) {
	html := `<html><body><article>
<h1>Visible article title</h1>
<p>This paragraph is visible to readers.</p>
<div style="display: none"><p>Display none text must be removed.</p></div>
<section style="color: red; display : none !important;"><p>Important hidden text must be removed.</p></section>
<div style="content-visibility: hidden;"><p>Content visibility hidden text must be removed.</p></div>
<p style="display:block">This paragraph remains visible.</p>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/hidden-content")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{
		"# Visible article title",
		"This paragraph is visible to readers.",
		"This paragraph remains visible.",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("visible article text %q was removed:\\n%s", expected, result.Text)
		}
	}
	for _, unwanted := range []string{
		"Display none text",
		"Important hidden text",
		"Content visibility hidden text",
	} {
		if strings.Contains(result.Text, unwanted) {
			t.Errorf("inline-hidden content leaked into article text %q:\\n%s", unwanted, result.Text)
		}
	}
}



func TestParseHTMLPreservesMergedAndMultiLevelTableCells(t *testing.T) {
	html := `<html><body><article>
<h1>Table example</h1>
<table>
  <thead>
    <tr><th rowspan="2">Region</th><th colspan="2">Sales</th></tr>
    <tr><th>Online</th><th>Store</th></tr>
  </thead>
  <tbody>
    <tr><td rowspan="2">North</td><td>120</td><td>80</td></tr>
    <tr><td>150</td><td>90</td></tr>
  </tbody>
</table>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/table")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{
		"| Region | Sales |  |",
		"| --- | --- | --- |",
		"|  | Online | Store |",
		"| North | 120 | 80 |",
		"|  | 150 | 90 |",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("article table does not preserve merged-cell layout %q:\\n%s", expected, result.Text)
		}
	}
}


func TestParseHTMLPreservesWrappedMixedNestedLists(t *testing.T) {
	html := `<html><body><article>
<h1>Installation steps</h1>
<ol start="2">
  <li>
    <p>Prepare the project</p>
    <div class="list-wrapper">
      <ul>
        <li>Install dependencies</li>
        <li>Configure the environment
          <div><ol start="4"><li>Set the API endpoint</li><li>Save the configuration</li></ol></div>
        </li>
      </ul>
    </div>
  </li>
  <li>Run the application</li>
</ol>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/lists")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{
		"2. Prepare the project",
		"  - Install dependencies",
		"  - Configure the environment",
		"    4. Set the API endpoint",
		"    5. Save the configuration",
		"3. Run the application",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("article list does not preserve nested structure %q:\\n%s", expected, result.Text)
		}
	}
	for _, duplicated := range []string{"Install dependencies", "Configure the environment", "Set the API endpoint"} {
		if got := strings.Count(result.Text, duplicated); got != 1 {
			t.Errorf("list item %q appears %d times, want 1:\\n%s", duplicated, got, result.Text)
		}
	}
}


func TestParseHTMLPrefersArticleOverNoisyMainWrapper(t *testing.T) {
	html := `<html><body><main>
<article>
  <h1>Focused article title</h1>
  <p>This is the actual article introduction with enough detail to identify the main subject.</p>
  <h2>Key findings</h2>
  <p>The article explains the findings and provides context for readers.</p>
</article>
<section class="top-stories">
  <h2>Popular stories</h2>
  <p>First unrelated story with a long summary that describes a different topic and should not be mixed into the article being collected.</p>
  <p>Second unrelated story with another long summary that adds substantial text to the surrounding page layout.</p>
  <p>Third unrelated story with additional background and details that belong to a recommendation feed rather than the article.</p>
  <p>Fourth unrelated story with enough descriptive content to make the main wrapper appear larger than the actual article.</p>
  <p>Fifth unrelated story with more text that must not appear in the extracted article content.</p>
</section>
</main></body></html>`
	result, err := ParseHTML(html, "https://example.com/focused-article")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{"# Focused article title", "## Key findings", "The article explains the findings"} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("article content is missing %q:\\n%s", expected, result.Text)
		}
	}
	for _, unwanted := range []string{"Popular stories", "First unrelated story", "Second unrelated story", "Fifth unrelated story"} {
		if strings.Contains(result.Text, unwanted) {
			t.Errorf("unrelated main-wrapper content leaked into article %q:\\n%s", unwanted, result.Text)
		}
	}
}


func TestParseHTMLRemovesDataMarkedPublisherWidgets(t *testing.T) {
	html := `<html><body><article>
<h1>Publisher article</h1>
<p>The article body contains useful reporting and detailed explanations for readers.</p>
<div data-ad-slot="top"><p>Ad slot widget noise.</p></div>
<div data-sponsored="true"><p>Sponsored widget noise.</p></div>
<div data-recommendation="related"><p>Recommendation widget noise.</p></div>
<div role="complementary"><p>Complementary sidebar noise.</p></div>
<section class="recommendation-card"><p>Related recommendation card noise.</p></section>
<section class="popular-posts"><p>Popular posts noise.</p></section>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/publisher")
	if err != nil { t.Fatalf("ParseHTML() error = %v", err) }
	for _, expected := range []string{"# Publisher article", "useful reporting and detailed explanations"} {
		if !strings.Contains(result.Text, expected) { t.Errorf("article text does not contain %q:\\n%s", expected, result.Text) }
	}
	for _, unwanted := range []string{"Ad slot widget", "Sponsored widget", "Recommendation widget", "Complementary sidebar", "Related recommendation card", "Popular posts noise"} {
		if strings.Contains(result.Text, unwanted) { t.Errorf("publisher widget leaked into article text %q:\\n%s", unwanted, result.Text) }
	}
}

func TestParseHTMLExtractsFigureCaptionsAndDefinitionLists(t *testing.T) {
	html := `<html><body><article>
<h1>Reference guide</h1>
<p>This guide explains the main concepts.</p>
<figure>
  <img src="/images/diagram.png" alt="Architecture diagram">
  <figcaption>Architecture diagram showing the request flow.</figcaption>
</figure>
<dl>
  <dt>Timeout</dt>
  <dd>The maximum time allowed for a request.</dd>
  <dt>Retry</dt>
  <dd>The number of additional attempts after a failure.</dd>
</dl>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/reference")
	if err != nil { t.Fatalf("ParseHTML() error = %v", err) }
	for _, expected := range []string{
		"*Caption: Architecture diagram showing the request flow.*",
		"**Timeout**",
		": The maximum time allowed for a request.",
		"**Retry**",
		": The number of additional attempts after a failure.",
	} {
		if !strings.Contains(result.Text, expected) { t.Errorf("semantic article block %q missing:\\n%s", expected, result.Text) }
	}
	if got := strings.Count(result.Text, "Architecture diagram showing the request flow."); got != 1 {
		t.Errorf("figure caption appears %d times, want 1:\\n%s", got, result.Text)
	}
	if len(result.Images) != 1 || result.Images[0] != "https://example.com/images/diagram.png" {
		t.Errorf("figure image extraction changed: %#v", result.Images)
	}
}

func TestParseHTMLPrefersStoryBodyInsideGenericContentWrapper(t *testing.T) {
	html := `<html><body>
<div id="content">
  <div class="story-body">
    <h1>Focused story title</h1>
    <p>The focused story contains the complete report and its relevant background for readers.</p>
    <h2>Background</h2>
    <p>The background section explains the context of the reported event.</p>
  </div>
  <section class="recommendation-card">
    <h2>Recommended reading</h2>
    <p>This unrelated recommendation has a long summary that should not be mixed into the focused story body.</p>
  </section>
  <section class="popular-posts">
    <h2>Popular posts</h2>
    <p>Another unrelated summary that belongs to the publisher home page rather than the story.</p>
  </section>
</div>
</body></html>`
	result, err := ParseHTML(html, "https://example.com/story")
	if err != nil { t.Fatalf("ParseHTML() error = %v", err) }
	for _, expected := range []string{"# Focused story title", "## Background", "complete report and its relevant background"} {
		if !strings.Contains(result.Text, expected) { t.Errorf("focused story is missing %q:\\n%s", expected, result.Text) }
	}
	for _, unwanted := range []string{"Recommended reading", "unrelated recommendation", "Popular posts", "Another unrelated summary"} {
		if strings.Contains(result.Text, unwanted) { t.Errorf("outer content wrapper leaked unrelated text %q:\\n%s", unwanted, result.Text) }
	}
}


func TestParseHTMLPreservesHeadersAndFootersInAllRecognizedArticleContainers(t *testing.T) {
	containers := []struct {
		name  string
		class string
	}{
		{name: "article main", class: "article-main"},
		{name: "post content", class: "post__content"},
		{name: "story body", class: "story-body"},
		{name: "story content", class: "story-content"},
		{name: "content body", class: "content-body"},
	}

	for _, container := range containers {
		t.Run(container.name, func(t *testing.T) {
			html := fmt.Sprintf(`<html><body>
<div class="%s">
  <header class="article-header"><h1>Article title in header</h1><p>By Article Author</p></header>
  <p>The main article paragraph contains the substantive explanation for this topic.</p>
  <footer class="article-footer"><p>Updated by Article Editor.</p></footer>
</div>
<header><p>Global header noise.</p></header>
<footer><p>Global footer noise.</p></footer>
</body></html>`, container.class)

			result, err := ParseHTML(html, "https://example.com/semantic-container")
			if err != nil {
				t.Fatalf("ParseHTML() error = %v", err)
			}
			for _, expected := range []string{
				"# Article title in header",
				"By Article Author",
				"substantive explanation",
				"Updated by Article Editor.",
			} {
				if !strings.Contains(result.Text, expected) {
					t.Errorf("article container %q lost %q:\\n%s", container.class, expected, result.Text)
				}
			}
			for _, unwanted := range []string{"Global header noise", "Global footer noise"} {
				if strings.Contains(result.Text, unwanted) {
					t.Errorf("global boilerplate leaked from container %q: %q\\n%s", container.class, unwanted, result.Text)
				}
			}
		})
	}
}


func TestParseHTMLPreservesDivBasedArticleMetadataBlocks(t *testing.T) {
	tests := []struct {
		name  string
		class string
	}{
		{name: "article header", class: "article-header"},
		{name: "post header", class: "post-header"},
		{name: "story header", class: "story-header"},
		{name: "entry footer", class: "entry-footer"},
		{name: "article footer", class: "article-footer"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			html := fmt.Sprintf(`<html><body>
<article>
  <div class="%s"><p>Article metadata that belongs in the collected document.</p></div>
  <h1>Article body title</h1>
  <p>The actual article body contains enough meaningful text for extraction.</p>
</article>
<div class="site-header"><p>Global site header noise.</p></div>
<div class="site-footer"><p>Global site footer noise.</p></div>
</body></html>`, tt.class)

			result, err := ParseHTML(html, "https://example.com/div-metadata")
			if err != nil {
				t.Fatalf("ParseHTML() error = %v", err)
			}
			if !strings.Contains(result.Text, "Article metadata that belongs in the collected document.") {
				t.Errorf("article metadata class %q was removed:\\n%s", tt.class, result.Text)
			}
			for _, unwanted := range []string{"Global site header noise", "Global site footer noise"} {
				if strings.Contains(result.Text, unwanted) {
					t.Errorf("global site boilerplate leaked: %q\\n%s", unwanted, result.Text)
				}
			}
		})
	}
}


func TestParseHTMLPreservesArticleMetadataWhenIDAndClassAreCombined(t *testing.T) {
	html := `<html><body>
<article>
  <div id="metadata" class="articleHeader"><p>Metadata identified by its class must remain.</p></div>
  <div id="entryFooter" class="metadata"><p>Metadata identified by its ID must remain.</p></div>
  <h1>Article title</h1>
  <p>The article body contains enough meaningful text to be selected correctly.</p>
</article>
</body></html>`
	result, err := ParseHTML(html, "https://example.com/combined-metadata")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{
		"Metadata identified by its class must remain.",
		"Metadata identified by its ID must remain.",
		"# Article title",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("article metadata was lost for %q:\\n%s", expected, result.Text)
		}
	}
}

func TestParseHTMLPreservesOrderedListValueAndReversedNumbering(t *testing.T) {
	html := `<html><body><article>
<h1>Numbered instructions</h1>
<ol start="4">
  <li>First item</li>
  <li value="9">Explicitly numbered item</li>
  <li>Following item</li>
</ol>
<ol reversed>
  <li>Countdown three</li>
  <li>Countdown two</li>
  <li>Countdown one</li>
</ol>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/list-numbering")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	for _, expected := range []string{
		"4. First item",
		"9. Explicitly numbered item",
		"10. Following item",
		"3. Countdown three",
		"2. Countdown two",
		"1. Countdown one",
	} {
		if !strings.Contains(result.Text, expected) {
			t.Errorf("ordered list numbering is missing %q:\\n%s", expected, result.Text)
		}
	}
}


func TestParseHTMLUsesSafeFenceForCodeContainingTildeMarkers(t *testing.T) {
	html := `<html><body><article>
<h1>Shell example</h1>
<pre><code class="language-text">before
~~~
~~~~
after</code></pre>
</article></body></html>`
	result, err := ParseHTML(html, "https://example.com/code-fence")
	if err != nil {
		t.Fatalf("ParseHTML() error = %v", err)
	}
	expected := "~~~~~text\nbefore\n~~~\n~~~~\nafter\n~~~~~"
	if !strings.Contains(result.Text, expected) {
		t.Errorf("code fence does not safely contain tilde markers:\\n%s", result.Text)
	}
}
