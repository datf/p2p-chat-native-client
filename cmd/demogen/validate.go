package main

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

const (
	warnSVGBytes = 1_800_000
	maxSVGBytes  = 2_500_000
	minFrameSize = 5_000
)

var (
	inlineEventRe = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
	externalURLRe = regexp.MustCompile(`(?i)\burl\(\s*['"]?\s*(https?:|//)`)
)

func validateSVG(svgPath string) error {
	raw, err := os.ReadFile(svgPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", svgPath, err)
	}
	if len(raw) > maxSVGBytes {
		return fmt.Errorf("SVG size %d exceeds hard limit %d bytes", len(raw), maxSVGBytes)
	}
	if len(raw) > warnSVGBytes {
		fmt.Fprintf(os.Stderr, "WARNING: %s is %d bytes (target <= %d bytes)\n", svgPath, len(raw), warnSVGBytes)
	}

	text := string(raw)
	lower := strings.ToLower(text)
	if strings.Contains(lower, "<script") {
		return fmt.Errorf("forbidden <script> element detected")
	}
	if strings.Contains(lower, "javascript:") {
		return fmt.Errorf("forbidden javascript: URI detected")
	}
	if inlineEventRe.MatchString(text) {
		return fmt.Errorf("forbidden inline event handler (on*=) detected")
	}
	if externalURLRe.MatchString(text) {
		return fmt.Errorf("forbidden external url(...) reference detected")
	}
	if !strings.Contains(lower, "prefers-reduced-motion") {
		return fmt.Errorf("missing prefers-reduced-motion accessibility fallback")
	}

	dec := xml.NewDecoder(bytes.NewReader(raw))
	var rootFound bool
	imageCount := 0

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid XML: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !rootFound {
			rootFound = true
			if se.Name.Local != "svg" {
				return fmt.Errorf("expected root element <svg>, got <%s>", se.Name.Local)
			}
			var viewBox string
			for _, attr := range se.Attr {
				if attr.Name.Local == "viewBox" {
					viewBox = attr.Value
				}
			}
			if viewBox != "0 0 1280 780" {
				return fmt.Errorf("expected viewBox=\"0 0 1280 780\", got %q", viewBox)
			}
		}

		for _, attr := range se.Attr {
			if attr.Name.Local == "href" {
				val := strings.TrimSpace(attr.Value)
				if !strings.HasPrefix(val, "#") &&
					!strings.HasPrefix(val, "data:image/webp;base64,") &&
					!strings.HasPrefix(val, "data:image/png;base64,") {
					return fmt.Errorf("forbidden href value %q (only internal #id or data:image/webp|png;base64 allowed)", val)
				}
			}
		}

		if se.Name.Local == "image" {
			imageCount++
			var href string
			for _, attr := range se.Attr {
				if attr.Name.Local == "href" {
					href = attr.Value
				}
			}
			idx := strings.Index(href, ",")
			if idx < 0 {
				return fmt.Errorf("image #%d missing data URI payload", imageCount)
			}
			decoded, err := base64.StdEncoding.DecodeString(href[idx+1:])
			if err != nil {
				return fmt.Errorf("image #%d invalid base64: %w", imageCount, err)
			}
			if len(decoded) < minFrameSize {
				return fmt.Errorf("image #%d decoded payload too small (%d bytes < %d)", imageCount, len(decoded), minFrameSize)
			}
		}
	}

	if !rootFound {
		return fmt.Errorf("empty XML document")
	}
	if imageCount != 7 {
		return fmt.Errorf("expected exactly 7 embedded <image> frames, found %d", imageCount)
	}
	return nil
}
