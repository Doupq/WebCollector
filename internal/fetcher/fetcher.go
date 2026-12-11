package fetcher

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultTimeout = 30 * time.Second
	defaultMaxSize = 50 << 20 // 50 MiB
	defaultAgent   = "WebCollector/1.0"
)

var (
	ErrInvalidURL              = errors.New("invalid resource URL")
	ErrTooLarge                = errors.New("resource exceeds maximum download size")
	ErrInvalidResourceContent  = errors.New("downloaded content does not match resource type")
)

// Config controls HTTP download behavior. Zero values use safe defaults.
type Config struct {
	Timeout   time.Duration
	MaxBytes  int64
	UserAgent string
}

// Downloader downloads HTTP(S) resources to a local directory.
type Downloader struct {
	client    *http.Client
	maxBytes  int64
	userAgent string
}

// HTTPStatusError reports a non-success HTTP response.
type HTTPStatusError struct {
	StatusCode int
	Status     string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("unexpected HTTP status: %s", e.Status)
}

 // HTTPResponseError attaches the successful HTTP response status to a
 // resource validation or processing error.
type HTTPResponseError struct {
	StatusCode int
	Err        error
}

func (e *HTTPResponseError) Error() string {
	return e.Err.Error()
}

func (e *HTTPResponseError) Unwrap() error {
	return e.Err
}

// DownloadResult describes a successfully saved resource.
type DownloadResult struct {
	URL            string `json:"url"`
	Path           string `json:"path"`
	FileName       string `json:"fileName"`
	ContentType         string `json:"contentType"`
	DetectedContentType string `json:"detectedContentType,omitempty"`
	Format              string `json:"format,omitempty"`
	ExtensionCorrected  bool   `json:"extensionCorrected,omitempty"`
	Size           int64  `json:"size"`
	SHA256         string `json:"sha256"`
	HTTPStatusCode int    `json:"httpStatusCode"`
	DurationMs     int64  `json:"durationMs"`
}

// New creates a downloader. A zero-valued Config uses the default timeout,
// maximum file size, and User-Agent.
func New(config Config) *Downloader {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	maxBytes := config.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxSize
	}

	userAgent := strings.TrimSpace(config.UserAgent)
	if userAgent == "" {
		userAgent = defaultAgent
	}

	return &Downloader{
		client:    &http.Client{Timeout: timeout},
		maxBytes:  maxBytes,
		userAgent: userAgent,
	}
}

// Download fetches rawURL and saves it under destDir without overwriting an
// existing file. The response body is streamed and limited to maxBytes.
func (d *Downloader) Download(ctx context.Context, rawURL string, destDir string) (*DownloadResult, error) {
	return d.download(ctx, rawURL, destDir, "")
}

// DownloadResource downloads a resource and verifies that its bytes match the
// expected image or audio category before publishing the file.
func (d *Downloader) DownloadResource(ctx context.Context, rawURL string, destDir string, expected ResourceType) (*DownloadResult, error) {
	if expected != ResourceImage && expected != ResourceAudio {
		return nil, fmt.Errorf("unsupported resource type %q", expected)
	}
	return d.download(ctx, rawURL, destDir, expected)
}

func (d *Downloader) download(ctx context.Context, rawURL string, destDir string, expected ResourceType) (*DownloadResult, error) {
	startedAt := time.Now()
	if d == nil {
		return nil, errors.New("downloader is nil")
	}

	parsedURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsedURL.Host == "" ||
		(parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return nil, fmt.Errorf("%w: %q", ErrInvalidURL, rawURL)
	}
	if strings.TrimSpace(destDir) == "" {
		return nil, errors.New("destination directory is empty")
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create download request: %w", err)
	}
	request.Header.Set("User-Agent", d.userAgent)

	response, err := d.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request resource: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, &HTTPStatusError{StatusCode: response.StatusCode, Status: response.Status}
	}
	if response.ContentLength > d.maxBytes {
		return nil, fmt.Errorf("%w: limit is %d bytes", ErrTooLarge, d.maxBytes)
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, fmt.Errorf("create destination directory: %w", err)
	}

	contentType := normalizeContentType(response.Header.Get("Content-Type"))
	fileName := responseFileName(response, parsedURL, contentType)
	tempFile, err := os.CreateTemp(destDir, ".webcollector-*.part")
	if err != nil {
		return nil, fmt.Errorf("create temporary download file: %w", err)
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)

	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tempFile, hash), io.LimitReader(response.Body, d.maxBytes+1))
	closeErr := tempFile.Close()
	if copyErr != nil {
		return nil, fmt.Errorf("write downloaded resource: %w", copyErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close temporary download file: %w", closeErr)
	}
	if written > d.maxBytes {
		return nil, fmt.Errorf("%w: limit is %d bytes", ErrTooLarge, d.maxBytes)
	}
	if expected != "" {
		if err := validateDownloadedContent(tempPath, contentType, expected); err != nil {
			return nil, &HTTPResponseError{StatusCode: response.StatusCode, Err: err}
		}
	}

	detectedContentType, format, detectedExtension, detectErr := detectMediaMetadata(tempPath)
	if detectErr != nil {
		return nil, fmt.Errorf("detect downloaded resource format: %w", detectErr)
	}
	extensionCorrected := false
	if detectedExtension != "" {
		fileName, extensionCorrected = reconcileFileExtension(fileName, detectedExtension)
	}

	finalPath, err := saveWithoutOverwrite(tempPath, destDir, fileName)
	if err != nil {
		return nil, fmt.Errorf("save downloaded resource: %w", err)
	}

	return &DownloadResult{
		URL:         parsedURL.String(),
		Path:        finalPath,
		FileName:    filepath.Base(finalPath),
		ContentType:         contentType,
		DetectedContentType: detectedContentType,
		Format:              format,
		ExtensionCorrected:  extensionCorrected,
		Size:                written,
		SHA256:         fmt.Sprintf("%x", hash.Sum(nil)),
		HTTPStatusCode: response.StatusCode,
		DurationMs:     time.Since(startedAt).Milliseconds(),
	}, nil
}

// detectMediaMetadata identifies a supported media format from its file signature.
func detectMediaMetadata(filePath string) (contentType, format, extension string, err error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", "", "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return "", "", "", err
	}
	if len(data) == 0 {
		return "", "", "", nil
	}

	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png", "png", ".png", nil
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg", "jpeg", ".jpg", nil
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif", "gif", ".gif", nil
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp", "webp", ".webp", nil
	}
	if len(data) >= 2 && string(data[:2]) == "BM" {
		return "image/bmp", "bmp", ".bmp", nil
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "<svg") || (strings.HasPrefix(lower, "<?xml") && strings.Contains(lower, "<svg")) {
		return "image/svg+xml", "svg", ".svg", nil
	}
	if len(data) >= 3 && string(data[:3]) == "ID3" {
		return "audio/mpeg", "mp3", ".mp3", nil
	}
	if len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0 {
		return "audio/mpeg", "mp3", ".mp3", nil
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return "audio/wav", "wav", ".wav", nil
	}
	if len(data) >= 4 && string(data[:4]) == "OggS" {
		return "audio/ogg", "ogg", ".ogg", nil
	}
	if len(data) >= 4 && string(data[:4]) == "fLaC" {
		return "audio/flac", "flac", ".flac", nil
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		brand := strings.TrimSpace(string(data[8:12]))
		if strings.HasPrefix(brand, "M4") || brand == "isom" || brand == "mp41" || brand == "mp42" {
			return "audio/mp4", "m4a", ".m4a", nil
		}
		return "video/mp4", "mp4", ".mp4", nil
	}
	if len(data) >= 2 && data[0] == 0xff && data[1]&0xf6 == 0xf0 {
		return "audio/aac", "aac", ".aac", nil
	}
	return "", "", "", nil
}

// reconcileFileExtension aligns a filename with the detected media signature.
func reconcileFileExtension(fileName, detectedExtension string) (string, bool) {
	if detectedExtension == "" {
		return fileName, false
	}
	currentExtension := strings.ToLower(filepath.Ext(fileName))
	if currentExtension == detectedExtension {
		return fileName, false
	}
	base := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	if base == "" {
		base = "resource"
	}
	return base + detectedExtension, true
}

func normalizeContentType(value string) string {
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return strings.TrimSpace(value)
	}
	return mediaType
}

func responseFileName(response *http.Response, resourceURL *url.URL, contentType string) string {
	if disposition := response.Header.Get("Content-Disposition"); disposition != "" {
		_, params, err := mime.ParseMediaType(disposition)
		if err == nil && params["filename"] != "" {
			if name := sanitizeFileName(params["filename"]); name != "" {
				return addExtension(name, contentType)
			}
		}
	}

	name := path.Base(resourceURL.EscapedPath())
	if name == "." || name == "/" || name == "" {
		name = "resource"
	} else if decoded, err := url.PathUnescape(name); err == nil {
		name = decoded
	}

	name = sanitizeFileName(name)
	if name == "" {
		name = "resource"
	}
	return addExtension(name, contentType)
}

func sanitizeFileName(name string) string {
	name = strings.TrimSpace(name)
	if index := strings.LastIndexAny(name, "/\\"); index >= 0 {
		name = name[index+1:]
	}

	var builder strings.Builder
	for _, char := range name {
		if char < 32 || strings.ContainsRune(`<>:"/\\|?*`, char) {
			builder.WriteRune('_')
			continue
		}
		builder.WriteRune(char)
	}

	name = strings.TrimRight(strings.TrimSpace(builder.String()), ". ")
	if name == "" || name == "." || name == ".." {
		return ""
	}

	base := strings.ToUpper(strings.TrimSuffix(name, filepath.Ext(name)))
	switch base {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		name = "_" + name
	}
	return name
}

func addExtension(name string, contentType string) string {
	if filepath.Ext(name) != "" {
		return name
	}

	extensions := map[string]string{
		"image/jpeg": ".jpg",
		"image/png":  ".png",
		"image/gif":  ".gif",
		"image/webp": ".webp",
		"image/svg+xml": ".svg",
		"audio/mpeg": ".mp3",
		"audio/ogg":  ".ogg",
		"audio/wav":  ".wav",
		"audio/mp4":  ".m4a",
	}
	if extension := extensions[contentType]; extension != "" {
		return name + extension
	}
	return name
}

func saveWithoutOverwrite(tempPath string, destDir string, fileName string) (string, error) {
	extension := filepath.Ext(fileName)
	base := strings.TrimSuffix(fileName, extension)

	for index := 0; ; index++ {
		candidateName := fileName
		if index > 0 {
			candidateName = fmt.Sprintf("%s (%d)%s", base, index, extension)
		}
		candidatePath := filepath.Join(destDir, candidateName)

		output, err := os.OpenFile(candidatePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}

		input, err := os.Open(tempPath)
		if err != nil {
			output.Close()
			os.Remove(candidatePath)
			return "", err
		}
		_, copyErr := io.Copy(output, input)
		inputCloseErr := input.Close()
		outputCloseErr := output.Close()
		if copyErr != nil {
			os.Remove(candidatePath)
			return "", copyErr
		}
		if inputCloseErr != nil {
			os.Remove(candidatePath)
			return "", inputCloseErr
		}
		if outputCloseErr != nil {
			os.Remove(candidatePath)
			return "", outputCloseErr
		}
		return candidatePath, nil
	}
}


// validateDownloadedContent checks both the server's declared media type and
// the downloaded file signature. Generic or missing Content-Type headers are
// accepted when the file signature is recognizable.
func validateDownloadedContent(filePath, contentType string, expected ResourceType) error {
	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open downloaded resource for validation: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return fmt.Errorf("read downloaded resource for validation: %w", err)
	}
	if len(data) == 0 {
		return fmt.Errorf("%w: downloaded file is empty", ErrInvalidResourceContent)
	}

	declared := strings.ToLower(strings.TrimSpace(contentType))
	if declared != "" && declared != "application/octet-stream" && declared != "binary/octet-stream" {
		if expected == ResourceImage && !strings.HasPrefix(declared, "image/") {
			return fmt.Errorf("%w: expected image but server returned %q", ErrInvalidResourceContent, declared)
		}
		if expected == ResourceAudio && !strings.HasPrefix(declared, "audio/") && declared != "video/mp4" {
			return fmt.Errorf("%w: expected audio but server returned %q", ErrInvalidResourceContent, declared)
		}
	}

	if expected == ResourceImage && !looksLikeImage(data) {
		return fmt.Errorf("%w: file signature is not a recognized image", ErrInvalidResourceContent)
	}
	if expected == ResourceAudio && !looksLikeAudio(data) {
		return fmt.Errorf("%w: file signature is not a recognized audio file", ErrInvalidResourceContent)
	}
	return nil
}

func looksLikeImage(data []byte) bool {
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return true
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return true
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return true
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return true
	}
	if len(data) >= 2 && string(data[:2]) == "BM" {
		return true
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "<svg") || (strings.HasPrefix(lower, "<?xml") && strings.Contains(lower, "<svg"))
}

func looksLikeAudio(data []byte) bool {
	if len(data) >= 3 && string(data[:3]) == "ID3" {
		return true
	}
	if len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0 {
		return true
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return true
	}
	if len(data) >= 4 && string(data[:4]) == "OggS" {
		return true
	}
	if len(data) >= 4 && string(data[:4]) == "fLaC" {
		return true
	}
	if len(data) >= 2 && data[0] == 0xff && data[1]&0xf6 == 0xf0 {
		return true
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return true
	}
	return false
}
