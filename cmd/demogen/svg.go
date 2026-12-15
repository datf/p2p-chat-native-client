package main

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"strings"
)

const (
	svgWidth     = 1280
	svgHeight    = 780
	totalSec     = 27.0
	crossfadeSec = 0.35
)

type stepPill struct {
	Act   int
	Label string
	X     int
	W     int
}

var stepPills = []stepPill{
	{Act: 1, Label: "1 Create", X: 40, W: 84},
	{Act: 2, Label: "2 Share", X: 132, W: 78},
	{Act: 3, Label: "3 Join", X: 218, W: 70},
	{Act: 4, Label: "4 Files & Calls", X: 296, W: 118},
	{Act: 5, Label: "5 Claim", X: 422, W: 78},
}

func assembleDemoSVG(outPath string, frames []CapturedFrame) error {
	if len(frames) != 7 {
		return fmt.Errorf("expected 7 frames, got %d", len(frames))
	}

	cwebpBin, _ := exec.LookPath("cwebp")
	var dataURIs []string
	for _, fr := range frames {
		uri, err := encodeFrameDataURI(fr, cwebpBin)
		if err != nil {
			return fmt.Errorf("encode frame %s: %w", fr.ID, err)
		}
		dataURIs = append(dataURIs, uri)
	}

	var sb strings.Builder
	sb.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 780" width="1280" height="780" role="img" aria-label="Cotilla native desktop client ephemeral end-to-end encrypted P2P chat walkthrough">`)
	sb.WriteString("\n  <title>Cotilla Native Client — Ephemeral E2EE P2P Chat Demo</title>\n")
	sb.WriteString(`  <defs>
    <clipPath id="viewport-clip">
      <rect x="40" y="76" width="1200" height="620" rx="12" />
    </clipPath>
    <linearGradient id="bg-grad" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#0b1118" />
      <stop offset="100%" stop-color="#111a24" />
    </linearGradient>
    <filter id="window-shadow" x="-5%" y="-5%" width="110%" height="110%">
      <feDropShadow dx="0" dy="14" stdDeviation="18" flood-color="#000000" flood-opacity="0.45" />
    </filter>
  </defs>
  <style>
    .frame { opacity: 0; }
`)

	for i, fr := range frames {
		idx := i + 1
		fmt.Fprintf(&sb, "    .f%d { animation: show%d %.2fs linear infinite; }\n", idx, idx, totalSec)
		sb.WriteString(buildKeyframesCSS(idx, fr.StartSec, fr.EndSec, i == 0, i == len(frames)-1))
	}

	sb.WriteString(`    .progress-fill {
      transform-origin: 40px 714px;
      animation: progress 27.00s linear infinite;
    }
    @keyframes progress {
      0% { transform: scaleX(0); }
      100% { transform: scaleX(1); }
    }
    @media (prefers-reduced-motion: reduce) {
      .frame { animation-timing-function: step-end !important; }
      .progress-fill { animation: none !important; opacity: 0.35; transform: scaleX(1); }
    }
  </style>

  <!-- Outer Dark Card Backdrop -->
  <rect width="1280" height="780" rx="20" fill="url(#bg-grad)" />

  <!-- Top Window Chrome -->
  <g filter="url(#window-shadow)">
    <rect x="40" y="34" width="1200" height="662" rx="14" fill="#0d141d" stroke="#223041" stroke-width="1.5" />
    <circle cx="64" cy="55" r="5.5" fill="#ff5f56" />
    <circle cx="82" cy="55" r="5.5" fill="#ffbd2e" />
    <circle cx="100" cy="55" r="5.5" fill="#27c93f" />
    <text x="640" y="59" text-anchor="middle" fill="#8fa3b8" font-size="13" font-family="ui-monospace, SFMono-Regular, Menlo, monospace">Cotilla Native — End-to-End Encrypted P2P Burner Room</text>
    <rect x="1126" y="44" width="96" height="22" rx="11" fill="#112822" stroke="#4edea3" stroke-opacity="0.45" stroke-width="1" />
    <text x="1174" y="59" text-anchor="middle" fill="#4edea3" font-size="11" font-weight="600" font-family="-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Inter, sans-serif">MLS · SFrame</text>
  </g>

  <!-- Clipped App Screenshot Stack -->
  <g clip-path="url(#viewport-clip)">
`)

	for i, uri := range dataURIs {
		fmt.Fprintf(&sb, `    <image class="frame f%d" x="40" y="76" width="1200" height="620" preserveAspectRatio="xMidYMid slice" href="%s" />`+"\n", i+1, uri)
	}
	sb.WriteString("  </g>\n")

	sb.WriteString(`
  <!-- Bottom Timeline Progress Bar -->
  <rect x="40" y="712" width="1200" height="4" rx="2" fill="#1e2a38" />
  <rect class="progress-fill" x="40" y="712" width="1200" height="4" rx="2" fill="#4edea3" />

  <!-- Step Pills & Synchronized Captions -->
`)

	for i, fr := range frames {
		fmt.Fprintf(&sb, "  <g class=\"frame f%d\">\n", i+1)
		for _, pill := range stepPills {
			fill := "#16202c"
			stroke := "#253447"
			txtColor := "#8fa3b8"
			if pill.Act == fr.ActIndex {
				fill = "#133228"
				stroke = "#4edea3"
				txtColor = "#4edea3"
			}
			fmt.Fprintf(&sb, `    <rect x="%d" y="730" width="%d" height="28" rx="14" fill="%s" stroke="%s" stroke-width="1" />`+"\n", pill.X, pill.W, fill, stroke)
			fmt.Fprintf(&sb, `    <text x="%d" y="748" text-anchor="middle" fill="%s" font-size="12" font-weight="600" font-family="-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Inter, sans-serif">%s</text>`+"\n",
				pill.X+pill.W/2, txtColor, xmlEscape(pill.Label))
		}
		fmt.Fprintf(&sb, `    <text x="524" y="743" fill="#f1f5f9" font-size="15" font-weight="700" font-family="-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Inter, sans-serif">%s</text>`+"\n", xmlEscape(fr.Title))
		fmt.Fprintf(&sb, `    <text x="524" y="762" fill="#94a3b8" font-size="13" font-family="-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Inter, sans-serif">%s</text>`+"\n", xmlEscape(fr.Subtitle))
		sb.WriteString("  </g>\n")
	}

	sb.WriteString("</svg>\n")

	return os.WriteFile(outPath, []byte(sb.String()), 0o644)
}

func buildKeyframesCSS(idx int, startSec, endSec float64, isFirst, isLast bool) string {
	pct := func(s float64) float64 {
		p := (s / totalSec) * 100.0
		if p < 0 {
			return 0
		}
		if p > 100 {
			return 100
		}
		return p
	}
	fadeInStart := pct(startSec)
	fadeInEnd := pct(startSec + crossfadeSec)
	fadeOutStart := pct(endSec)
	fadeOutEnd := pct(endSec + crossfadeSec)

	if isFirst {
		return fmt.Sprintf(`    @keyframes show%d {
      0%% { opacity: 1; }
      %.2f%% { opacity: 1; }
      %.2f%% { opacity: 0; }
      98.70%% { opacity: 0; }
      100%% { opacity: 1; }
    }
`, idx, fadeOutStart, fadeOutEnd)
	}
	if isLast {
		return fmt.Sprintf(`    @keyframes show%d {
      0%% { opacity: 0; }
      %.2f%% { opacity: 0; }
      %.2f%% { opacity: 1; }
      98.70%% { opacity: 1; }
      100%% { opacity: 0; }
    }
`, idx, fadeInStart, fadeInEnd)
	}
	return fmt.Sprintf(`    @keyframes show%d {
      0%% { opacity: 0; }
      %.2f%% { opacity: 0; }
      %.2f%% { opacity: 1; }
      %.2f%% { opacity: 1; }
      %.2f%% { opacity: 0; }
      100%% { opacity: 0; }
    }
`, idx, fadeInStart, fadeInEnd, fadeOutStart, fadeOutEnd)
}

func encodeFrameDataURI(fr CapturedFrame, cwebpBin string) (string, error) {
	if cwebpBin != "" && fr.PNGPath != "" {
		tmpWebP := fr.PNGPath + ".tmp.webp"
		defer os.Remove(tmpWebP)
		cmd := exec.Command(cwebpBin, "-quiet", "-q", "82", fr.PNGPath, "-o", tmpWebP)
		if err := cmd.Run(); err == nil {
			if raw, err := os.ReadFile(tmpWebP); err == nil && len(raw) > 0 {
				return "data:image/webp;base64," + base64.StdEncoding.EncodeToString(raw), nil
			}
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, fr.Image); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}
