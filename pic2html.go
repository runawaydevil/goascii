package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
)

const (
	defaultWidth      = 130
	defaultCharacters = "01"
	asciiHeightScale  = 0.58
	maxImageBytes     = 8 << 20
	maxRedirects      = 4
	requestTimeout    = 8 * time.Second
)

type parameters struct {
	bgcolor    string
	browser    string
	characters string
	contrast   int
	fontsize   string
	grayscale  int
	texttype   string
	width      int

	intensity string
	textcolor string
	invert    int
}

type pageData struct {
	Title       string
	ASCII       template.HTML
	SourceLabel string
	SourceURL   string
	StatusLine  string
	Error       string
}

func defaults() parameters {
	return parameters{
		bgcolor:    "BLACK",
		browser:    "firefox",
		characters: defaultCharacters,
		contrast:   0,
		fontsize:   "-3",
		grayscale:  0,
		texttype:   "sequence",
		width:      defaultWidth,
		intensity:  " `.-:/+osyhdmNM",
		invert:     0,
		textcolor:  "BLACK",
	}
}

func nextChar(kind, characters string) func() string {
	chars := []rune(characters)
	if len(chars) == 0 {
		chars = []rune(defaultCharacters)
	}
	if kind == "random" {
		rng := rand.New(rand.NewSource(time.Now().UnixNano()))
		return func() string {
			return string(chars[rng.Intn(len(chars))])
		}
	}
	counter := 0
	return func() string {
		i := counter % len(chars)
		counter++
		return string(chars[i])
	}
}

func convertImage(img image.Image, settings map[string]string) (template.HTML, error) {
	p := defaults()

	if v := settings["bgcolor"]; v != "" {
		p.bgcolor = v
	}
	if v := settings["browser"]; v != "" {
		p.browser = v
	}
	if v := settings["characters"]; v != "" {
		p.characters = v
	}
	if v := settings["contrast"]; v != "" {
		p.contrast, _ = strconv.Atoi(v)
	}
	if v := settings["fontsize"]; v != "" {
		p.fontsize = v
	}
	if v := settings["grayscale"]; v != "" {
		p.grayscale, _ = strconv.Atoi(v)
	}
	if v := settings["textType"]; v != "" {
		p.texttype = v
	}
	if v := settings["width"]; v != "" {
		p.width, _ = strconv.Atoi(v)
		if p.width < 1 || p.width > 500 {
			p.width = defaultWidth
		}
	}

	if p.contrast != 0 {
		img = applyContrast(img)
	}

	height := int(float64(p.width) * (float64(img.Bounds().Dy()) / float64(img.Bounds().Dx())) * asciiHeightScale)
	if height < 1 {
		height = 1
	}

	resized, err := resize(img, p.width, height)
	if err != nil {
		return "", err
	}

	m, ok := resized.(*image.RGBA)
	if !ok {
		return "", errors.New("failed to prepare image buffer")
	}

	switch p.grayscale {
	case 1:
		grayscale(m)
	case 2:
		monochrome(m)
	}

	var buffer bytes.Buffer
	next := nextChar(p.texttype, p.characters)
	b := m.Bounds()

	buffer.WriteString(`<div class="ascii-frame"><pre class="ascii-art">`)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		j := m.PixOffset(0, y)
		current := uint(m.Pix[j+0])<<16 | uint(m.Pix[j+1])<<8 | uint(m.Pix[j+2])
		buffer.WriteString(`<span style="color:#`)
		buffer.WriteString(hex(current))
		buffer.WriteString(`">`)
		buffer.WriteString(html.EscapeString(next()))
		previous := current

		for x := b.Min.X + 1; x < b.Max.X; x++ {
			i := m.PixOffset(x, y)
			current = uint(m.Pix[i+0])<<16 | uint(m.Pix[i+1])<<8 | uint(m.Pix[i+2])
			if previous != current {
				buffer.WriteString(`</span><span style="color:#`)
				buffer.WriteString(hex(current))
				buffer.WriteString(`">`)
			}
			buffer.WriteString(html.EscapeString(next()))
			previous = current
		}

		buffer.WriteString("</span>\n")
	}
	buffer.WriteString("</pre></div>")

	return template.HTML(buffer.String()), nil
}

func applyContrast(img image.Image) image.Image {
	src, ok := img.(*image.RGBA)
	if !ok {
		cloned, err := resize(img, img.Bounds().Dx(), img.Bounds().Dy())
		if err != nil {
			return img
		}
		src, _ = cloned.(*image.RGBA)
	}

	if src == nil {
		return img
	}

	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)

	for i := 0; i < len(out.Pix); i += 4 {
		out.Pix[i+0] = contrastValue(out.Pix[i+0])
		out.Pix[i+1] = contrastValue(out.Pix[i+1])
		out.Pix[i+2] = contrastValue(out.Pix[i+2])
	}

	return out
}

func contrastValue(v uint8) uint8 {
	n := (float64(v) - 128.0) * 1.22
	n += 128.0
	if n < 0 {
		return 0
	}
	if n > 255 {
		return 255
	}
	return uint8(n)
}

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags)
	app := newApp(logger)
	logger.Printf("ASCII server listening on http://localhost:%s", app.port)
	if err := http.ListenAndServe(":"+app.port, app.routes()); err != nil {
		logger.Fatal(err)
	}
}

type app struct {
	logger     *log.Logger
	httpClient *http.Client
	port       string
	demoPath   string
}

func newApp(logger *log.Logger) *app {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           safeDialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   requestTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			return validateRemoteURL(req.URL)
		},
	}

	return &app{
		logger:     logger,
		httpClient: client,
		port:       envOrDefault("PORT", "8080"),
		demoPath:   filepath.Join("img", "cat.png"),
	}
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/img/", http.StripPrefix("/img/", http.FileServer(http.Dir("img"))))
	mux.HandleFunc("/", a.handleHome)
	return mux
}

func (a *app) handleHome(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sourceURL := strings.TrimSpace(r.URL.Query().Get("url"))
	start := time.Now()

	img, sourceLabel, sourceDisplay, err := a.loadImage(r.Context(), sourceURL)
	if err != nil {
		a.renderPage(w, http.StatusBadRequest, pageData{
			Title:       "ASCII Terminal",
			SourceLabel: "source:error",
			SourceURL:   sourceDisplay,
			StatusLine:  "status:error",
			Error:       err.Error(),
		})
		return
	}

	ascii, err := convertImage(img, map[string]string{
		"width":      strconv.Itoa(defaultWidth),
		"textType":   "sequence",
		"characters": defaultCharacters,
	})
	if err != nil {
		a.renderPage(w, http.StatusInternalServerError, pageData{
			Title:       "ASCII Terminal",
			SourceLabel: sourceLabel,
			SourceURL:   sourceDisplay,
			StatusLine:  "status:error",
			Error:       "could not render image as ASCII",
		})
		return
	}

	a.renderPage(w, http.StatusOK, pageData{
		Title:       "ASCII Terminal",
		ASCII:       ascii,
		SourceLabel: sourceLabel,
		SourceURL:   sourceDisplay,
		StatusLine:  fmt.Sprintf("status:rendered in %s", time.Since(start).Round(time.Millisecond)),
	})
}

func (a *app) loadImage(ctx context.Context, sourceURL string) (image.Image, string, string, error) {
	if sourceURL == "" {
		f, err := os.Open(a.demoPath)
		if err != nil {
			return nil, "source: cat.png", "/img/cat.png", errors.New("demo image is unavailable")
		}
		defer f.Close()

		img, _, err := image.Decode(f)
		if err != nil {
			return nil, "source: cat.png", "/img/cat.png", errors.New("demo image is invalid")
		}
		return img, "source: cat.png", "/img/cat.png", nil
	}

	u, err := url.Parse(sourceURL)
	if err != nil {
		return nil, "source: remote", sourceURL, errors.New("invalid image URL")
	}
	if err := validateRemoteURL(u); err != nil {
		return nil, "source: remote", sourceURL, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "source: remote", sourceURL, errors.New("invalid image request")
	}
	req.Header.Set("User-Agent", "ascii-terminal/1.0")
	req.Header.Set("Accept", "image/*")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, "source: remote", sourceURL, errors.New("failed to fetch remote image")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "source: remote", sourceURL, fmt.Errorf("image request returned %s", resp.Status)
	}

	contentType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if contentType != "" && !strings.HasPrefix(contentType, "image/") {
		return nil, "source: remote", sourceURL, errors.New("remote content is not an image")
	}

	limited := io.LimitReader(resp.Body, maxImageBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, "source: remote", sourceURL, errors.New("failed to read remote image")
	}
	if len(body) > maxImageBytes {
		return nil, "source: remote", sourceURL, errors.New("remote image is too large")
	}

	img, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, "source: remote", sourceURL, errors.New("failed to decode remote image")
	}

	return img, "source: remote", sourceURL, nil
}

func (a *app) renderPage(w http.ResponseWriter, status int, data pageData) {
	if data.Title == "" {
		data.Title = "ASCII Terminal"
	}
	if data.SourceLabel == "" {
		data.SourceLabel = "source:unknown"
	}
	if data.SourceURL == "" {
		data.SourceURL = "/img/cat.png"
	}
	if data.StatusLine == "" {
		data.StatusLine = "status:idle"
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)

	if err := pageTemplate.Execute(w, data); err != nil {
		a.logger.Printf("render error: %v", err)
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func validateRemoteURL(u *url.URL) error {
	if u == nil {
		return errors.New("invalid image URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("image URL must use http or https")
	}
	if u.Host == "" {
		return errors.New("image URL must include a host")
	}

	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return errors.New("image URL must include a host")
	}
	if isBlockedHostname(host) {
		return errors.New("target host is not allowed")
	}

	ips, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip", host)
	if err != nil {
		return errors.New("failed to resolve image host")
	}
	if len(ips) == 0 {
		return errors.New("failed to resolve image host")
	}
	for _, ip := range ips {
		if !ip.IsValid() || isPrivateOrLocal(ip) {
			return errors.New("target host is not allowed")
		}
	}

	return nil
}

func isBlockedHostname(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		return isPrivateOrLocal(addr)
	}

	return false
}

func isPrivateOrLocal(ip netip.Addr) bool {
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

func safeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if isBlockedHostname(host) {
		return nil, errors.New("blocked host")
	}

	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if isPrivateOrLocal(ip) {
			return nil, errors.New("blocked host")
		}
	}

	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

var pageTemplate = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{.Title}}</title>
  <style>
    :root {
      --bg: #020202;
      --panel: rgba(255, 255, 255, 0.04);
      --line: rgba(255, 255, 255, 0.1);
      --text: #f3f3ef;
      --muted: #b7b7b0;
      --error: #ffb4a8;
    }

    * { box-sizing: border-box; }

    body {
      margin: 0;
      min-height: 100vh;
      background:
        radial-gradient(circle at top left, rgba(255,255,255,0.05), transparent 28rem),
        linear-gradient(180deg, rgba(255,255,255,0.03), transparent 18rem),
        var(--bg);
      color: var(--text);
      font-family: "IBM Plex Mono", "SFMono-Regular", Consolas, "Liberation Mono", Menlo, monospace;
    }

    .shell {
      position: relative;
      min-height: 100vh;
      padding: 2rem 1.25rem 2rem;
    }

    .meta {
      margin-bottom: 1.25rem;
      max-width: min(34rem, 100%);
      color: var(--muted);
      font-size: 0.82rem;
      line-height: 1.55;
      text-align: left;
      white-space: pre-line;
    }

    .terminal {
      margin-bottom: 1.5rem;
      color: var(--text);
      font-size: 0.82rem;
      line-height: 1.6;
      max-width: min(42rem, 100%);
    }

    .terminal-output {
      white-space: pre-wrap;
      word-break: break-word;
    }

    .terminal-line {
      display: inline-flex;
      align-items: center;
      gap: 0.08ch;
      white-space: nowrap;
      max-width: 100%;
      position: relative;
      cursor: text;
      border: 0;
      outline: none;
    }

    .terminal-prompt {
      color: var(--muted);
      flex: 0 0 auto;
    }

    .terminal-line:focus-visible {
      outline: 1px solid rgba(255, 255, 255, 0.18);
      outline-offset: 0.22rem;
    }

    .terminal-current {
      display: inline;
      min-width: 0;
      color: var(--text);
    }

    .terminal-cursor {
      display: inline-block;
      width: 0.62ch;
      height: 1.05em;
      background: var(--text);
      vertical-align: middle;
      animation: blink 1s steps(1, end) infinite;
    }

    .canvas {
      width: max-content;
      max-width: 100%;
      margin: 0;
      padding: 0;
      overflow: auto;
    }

    .ascii-frame {
      display: inline-block;
    }

    .ascii-art {
      margin: 0;
      color: var(--text);
      font-size: clamp(0.34rem, 0.55vw, 0.6rem);
      line-height: 1;
      white-space: pre;
    }

    .error {
      color: var(--error);
      font-size: 0.95rem;
      line-height: 1.6;
      white-space: pre-wrap;
    }

    @media (max-width: 900px) {
      .shell {
        padding-top: 0.75rem;
      }

      .meta {
        text-align: left;
      }

      .canvas {
        margin-left: 0;
      }
    }

    @keyframes blink {
      0%, 49% { opacity: 1; }
      50%, 100% { opacity: 0; }
    }
  </style>
</head>
<body>
  <main class="shell">
    <div class="meta">goASCII - developed by Pablo Murad - 2026
{{.SourceLabel}}
{{.StatusLine}}</div>

    <section class="terminal" aria-label="terminal prompt">
      <div class="terminal-output" id="terminal-output">Type help for usage.</div>
      <div id="terminal-line" class="terminal-line" tabindex="0" role="textbox" aria-label="terminal input" aria-multiline="false">
        <span class="terminal-prompt">guest@goascii:~$</span>
        <span id="terminal-current" class="terminal-current"></span>
        <span class="terminal-cursor" aria-hidden="true"></span>
      </div>
    </section>

    <section class="canvas" aria-live="polite">
      {{if .Error}}
        <div class="error">{{.Error}}

source: {{.SourceURL}}</div>
      {{else}}
        {{.ASCII}}
      {{end}}
    </section>
  </main>
  <script>
    (() => {
      const line = document.getElementById("terminal-line");
      const output = document.getElementById("terminal-output");
      const current = document.getElementById("terminal-current");
      if (!line || !output || !current) return;

      const promptLabel = "guest@goascii:~$";
      const helpText = [
        "goASCII help",
        "",
        "Render ASCII from the current page URL.",
        "Append ?url=https://... to this site address.",
        "Accepted sources: public http/https image URLs.",
        "Example: /?url=https://example.com/cat.png",
        "Available commands:",
        "  help  Show this help message."
      ].join("\n");
      let command = "";

      const renderLines = (lines) => {
        output.textContent = lines.join("\n\n");
      };

      const syncCurrentValue = () => {
        current.textContent = command;
      };

      const shouldIgnoreKey = (event) => {
        if (event.ctrlKey || event.metaKey || event.altKey) return true;
        const target = event.target;
        if (!target) return false;
        const tagName = target.tagName;
        return tagName === "INPUT" || tagName === "TEXTAREA" || target.isContentEditable;
      };

      const handleCommand = (rawValue) => {
        const value = rawValue.trim();
        if (!value) return;

        const lines = [promptLabel + " " + value];
        if (value.toLowerCase() === "help") {
          lines.push(helpText);
        } else {
          lines.push("unknown command: " + value + "\nType help for usage.");
        }
        renderLines(lines);
      };

      const handleTerminalKeydown = (event) => {
        if (shouldIgnoreKey(event)) return;

        if (event.key === "Enter") {
          event.preventDefault();
          handleCommand(command);
          command = "";
          syncCurrentValue();
          return;
        }

        if (event.key === "Backspace") {
          event.preventDefault();
          command = command.slice(0, -1);
          syncCurrentValue();
          return;
        }

        if (event.key === "Escape") {
          event.preventDefault();
          command = "";
          syncCurrentValue();
          return;
        }

        if (event.key.length === 1) {
          event.preventDefault();
          command += event.key;
          syncCurrentValue();
        }
      };

      document.addEventListener("keydown", handleTerminalKeydown);
      document.addEventListener("pointerdown", () => line.focus());
      line.addEventListener("pointerdown", () => line.focus());
      window.addEventListener("load", () => {
        syncCurrentValue();
        line.focus();
      });
    })();
  </script>
</body>
</html>
`))
