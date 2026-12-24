package web

import (
	"fmt"
	"html/template"
)

// iconPaths are the dashboard's icons: strokes on a 24-unit grid. The CSP
// allows no inline style, so app.css sizes them (.i).
var iconPaths = map[string]string{
	"open":    `<path d="M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5"/>`,
	"term":    `<path d="M4 5h16v14H4zM8 10l3 2.5L8 15M13 15h4"/>`,
	"agent":   `<path d="M5 5h14v11h-7l-4 4v-4H5zM9.5 10.5h.01M14.5 10.5h.01"/>`,
	"test":    `<path d="M9 4h6M10 4v6l-5 9h14l-5-9V4M8 14h8"/>`,
	"play":    `<path d="M7 5l12 7-12 7z"/>`,
	"stop":    `<path d="M6 6h12v12H6z"/>`,
	"restart": `<path d="M19 12a7 7 0 1 1-2-5l2 2M19 4v5h-5"/>`,
	"logs":    `<path d="M5 7h14M5 12h14M5 17h9"/>`,
	"plus":    `<path d="M12 5v14M5 12h14"/>`,
	"down":    `<path d="M6 9l6 6 6-6"/>`,
	"left":    `<path d="M15 6l-6 6 6 6"/>`,
	"more":    `<path d="M5 12h.01M12 12h.01M19 12h.01"/>`,
	"need":    `<path d="M12 4l8 8-8 8-8-8zM12 9v4M12 15.5h.01"/>`,
}

// icon is the named icon as inline SVG, hidden from screen readers: the
// button or link it sits in carries the words.
func icon(name string) (template.HTML, error) {
	p, ok := iconPaths[name]
	if !ok {
		return "", fmt.Errorf("no icon %q", name)
	}
	return template.HTML(`<svg class="i i-` + name + `" viewBox="0 0 24 24" aria-hidden="true">` + p + `</svg>`), nil
}
