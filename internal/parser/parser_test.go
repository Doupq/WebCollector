package parser

import (
	"reflect"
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

	expectedText := "第一课：日语听力 これは日本語のテストです。 第一课 关于我们 无效链接"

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
