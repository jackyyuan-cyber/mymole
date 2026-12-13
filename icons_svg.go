package main

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// fallbackSVGPaths defines crisp 24x24 stroke-based SVG fallback icons for every SF Symbol used in Clearspace,
// so Windows and non-Apple platforms render sharp, theme-tinted vector icons via sfsymbols.Symbol().Fallback().
var fallbackSVGPaths = map[string]string{
	"app.badge.checkmark":                    `<rect x="3" y="3" width="15" height="15" rx="3"/><path d="M9 12l2 2 4-4"/><path d="M18 11v6a2 2 0 0 1-2 2h-6"/>`,
	"app.dashed":                             `<rect x="4" y="4" width="16" height="16" rx="4" stroke-dasharray="3 2.5"/>`,
	"arrow.clockwise":                        `<path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/>`,
	"arrow.down.circle":                      `<circle cx="12" cy="12" r="9"/><path d="M12 8v8"/><path d="M8.5 12.5L12 16l3.5-3.5"/>`,
	"arrow.down.right.and.arrow.up.left":     `<path d="M4 4l6 6"/><path d="M10 4v6H4"/><path d="M20 20l-6-6"/><path d="M14 20v-6h6"/>`,
	"arrow.up.arrow.down":                    `<path d="M7 18V6"/><path d="M4 9l3-3 3 3"/><path d="M17 6v12"/><path d="M14 15l3 3 3-3"/>`,
	"arrow.up.right":                         `<path d="M7 17L17 7"/><path d="M8 7h9v9"/>`,
	"arrow.up.right.square":                  `<rect x="3" y="3" width="18" height="18" rx="3"/><path d="M9 15l6-6"/><path d="M10 9h5v5"/>`,
	"bolt.shield":                            `<path d="M12 3l7 3v5c0 4.5-3 8.3-7 10-4-1.7-7-5.5-7-10V6l7-3z"/><path d="M13 8l-3 4h3l-1 4 3-4h-3l1-4z"/>`,
	"bolt.shield.fill":                       `<path d="M12 3l7 3v5c0 4.5-3 8.3-7 10-4-1.7-7-5.5-7-10V6l7-3z"/><path d="M13 8l-3 4h3l-1 4 3-4h-3l1-4z"/>`,
	"books.vertical":                         `<rect x="4" y="4" width="4" height="16" rx="1"/><rect x="10" y="4" width="4" height="16" rx="1"/><path d="M16 5l4 1-3 14-4-1z"/>`,
	"chart.pie":                              `<path d="M21 12A9 9 0 1 1 12 3v9z"/><path d="M15 3.5A9 9 0 0 1 20.5 9H15z"/>`,
	"checkmark":                              `<path d="M5 13l4 4L19 7"/>`,
	"checkmark.circle":                       `<circle cx="12" cy="12" r="9"/><path d="M8.5 12.5l2.3 2.3 4.7-4.8"/>`,
	"checkmark.circle.fill":                  `<circle cx="12" cy="12" r="9"/><path d="M8.5 12.5l2.3 2.3 4.7-4.8"/>`,
	"checkmark.shield.fill":                  `<path d="M12 3l7 3v5c0 4.5-3 8.3-7 10-4-1.7-7-5.5-7-10V6l7-3z"/><path d="M9 12l2 2 4-4"/>`,
	"chevron.left":                           `<path d="M15 6l-6 6 6 6"/>`,
	"chevron.left.forwardslash.chevron.right": `<path d="M8 8l-4 4 4 4"/><path d="M16 8l4 4-4 4"/><path d="M14 5l-4 14"/>`,
	"clock.arrow.circlepath":                 `<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l3 2"/>`,
	"doc":                                    `<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/>`,
	"doc.fill":                               `<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/>`,
	"doc.text":                               `<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/><path d="M9 12h6"/><path d="M9 16h6"/>`,
	"doc.text.magnifyingglass":               `<path d="M6 3h8l4 4v5"/><path d="M14 3v4h4"/><path d="M6 3v18h6"/><circle cx="16" cy="16" r="3"/><path d="M18.5 18.5L21 21"/>`,
	"exclamationmark.triangle":               `<path d="M12 3L2.5 20h19L12 3z"/><path d="M12 10v4"/><circle cx="12" cy="17" r="0.8"/>`,
	"exclamationmark.triangle.fill":          `<path d="M12 3L2.5 20h19L12 3z"/><path d="M12 10v4"/><circle cx="12" cy="17" r="0.8"/>`,
	"externaldrive":                          `<rect x="3" y="6" width="18" height="12" rx="2.5"/><path d="M3 14h18"/><circle cx="17" cy="16" r="0.8"/>`,
	"folder":                                 `<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`,
	"folder.fill":                            `<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`,
	"folder.badge.minus":                     `<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v4"/><path d="M3 7v10a2 2 0 0 0 2 2h8"/><path d="M15 17h6"/>`,
	"gauge.with.dots.needle.67percent":       `<path d="M4.5 16.5a9 9 0 1 1 15 0"/><path d="M12 14l4-5"/><circle cx="12" cy="14" r="1.5"/>`,
	"gearshape":                              `<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 .92-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51.92H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`,
	"globe":                                  `<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a13 13 0 0 1 0 18"/><path d="M12 3a13 13 0 0 0 0 18"/>`,
	"house":                                  `<path d="M3 11l9-7 9 7"/><path d="M5 10v10h14V10"/>`,
	"info.circle":                            `<circle cx="12" cy="12" r="9"/><path d="M12 11v5"/><circle cx="12" cy="8" r="0.8"/>`,
	"internaldrive":                          `<rect x="4" y="4" width="16" height="16" rx="2.5"/><path d="M4 15h16"/><circle cx="16.5" cy="17.5" r="0.8"/>`,
	"lock.shield":                            `<path d="M12 3l7 3v5c0 4.5-3 8.3-7 10-4-1.7-7-5.5-7-10V6l7-3z"/><rect x="9" y="11" width="6" height="5" rx="1"/><path d="M10.5 11V9.5a1.5 1.5 0 0 1 3 0V11"/>`,
	"lock.shield.fill":                       `<path d="M12 3l7 3v5c0 4.5-3 8.3-7 10-4-1.7-7-5.5-7-10V6l7-3z"/><rect x="9" y="11" width="6" height="5" rx="1"/><path d="M10.5 11V9.5a1.5 1.5 0 0 1 3 0V11"/>`,
	"magnifyingglass":                        `<circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5L20.5 20.5"/>`,
	"nosign":                                 `<circle cx="12" cy="12" r="9"/><path d="M5.6 5.6l12.8 12.8"/>`,
	"opticaldiscdrive":                       `<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="2.5"/>`,
	"paintbrush.fill":                        `<path d="M18.5 3.5l2 2-9.5 9.5-3 1 1-3z"/><path d="M7 16c-2 0-3 1.5-3 3.5 1.5 0 4.5.5 5.5-1.5"/>`,
	"power":                                  `<path d="M12 3v8"/><path d="M17.5 6.5a8 8 0 1 1-11 0"/>`,
	"shield.lefthalf.filled":                 `<path d="M12 3l7 3v5c0 4.5-3 8.3-7 10-4-1.7-7-5.5-7-10V6l7-3z"/><path d="M12 3v18"/>`,
	"shippingbox":                            `<path d="M12 3l8 4.5v9L12 21l-8-4.5v-9z"/><path d="M12 12l8-4.5"/><path d="M12 12v9"/><path d="M12 12L4 7.5"/>`,
	"sidebar.left":                           `<rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M9 4v16"/>`,
	"sidebar.right":                          `<rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M15 4v16"/>`,
	"slider.horizontal.3":                    `<path d="M4 6h16"/><path d="M4 12h16"/><path d="M4 18h16"/><circle cx="9" cy="6" r="2"/><circle cx="15" cy="12" r="2"/><circle cx="10" cy="18" r="2"/>`,
	"circle.lefthalf.filled":                 `<circle cx="12" cy="12" r="9"/><path d="M12 3v18"/><path d="M8 4.5v15"/><path d="M4.5 8v8"/>`,
	"sun.max":                                `<circle cx="12" cy="12" r="4"/><path d="M12 2v3"/><path d="M12 19v3"/><path d="M2 12h3"/><path d="M19 12h3"/><path d="M4.9 4.9l2.1 2.1"/><path d="M17 17l2.1 2.1"/><path d="M4.9 19.1L7 17"/><path d="M17 7l2.1-2.1"/>`,
	"sparkles":                               `<path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/><path d="M19 3l.7 2L22 5.7 19.7 6.4 19 8.5l-.7-2.1L16 5.7l2.3-.7z"/>`,
	"square.stack.3d.up":                     `<path d="M12 3l8 4.5-8 4.5-8-4.5z"/><path d="M4 12l8 4.5 8-4.5"/><path d="M4 16.5L12 21l8-4.5"/>`,
	"stethoscope":                            `<path d="M6 4v5a4 4 0 0 0 8 0V4"/><path d="M10 13v3a4 4 0 0 0 8 0v-2"/><circle cx="18" cy="12" r="2"/>`,
	"stop.fill":                              `<rect x="6" y="6" width="12" height="12" rx="2"/>`,
	"terminal":                               `<rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M7 9l3 3-3 3"/><path d="M12 15h5"/>`,
	"touchid":                                `<path d="M7 11a5 5 0 0 1 10 0v3"/><path d="M10 11a2 2 0 0 1 4 0v5"/><path d="M4.5 12a7.5 7.5 0 0 1 15 0v2"/>`,
	"trash":                                  `<path d="M4 7h16"/><path d="M9 7V4h6v3"/><path d="M6 7l1 13h10l1-13"/><path d="M10 11v6"/><path d="M14 11v6"/>`,
	"tray.and.arrow.up":                      `<path d="M4 13v6h16v-6"/><path d="M12 15V5"/><path d="M8.5 8.5L12 5l3.5 3.5"/>`,
	"viewfinder":                             `<path d="M4 8V5a1 1 0 0 1 1-1h3"/><path d="M16 4h3a1 1 0 0 1 1 1v3"/><path d="M20 16v3a1 1 0 0 1-1 1h-3"/><path d="M8 20H5a1 1 0 0 1-1-1v-3"/><circle cx="12" cy="12" r="2.5"/>`,
	"waveform.path.ecg":                      `<path d="M3 12h4l2-6 4 12 2-6h6"/>`,
	"xmark":                                  `<path d="M6 6l12 12"/><path d="M18 6L6 18"/>`,
	"xmark.circle.fill":                      `<circle cx="12" cy="12" r="9"/><path d="M9 9l6 6"/><path d="M15 9l-6 6"/>`,
}

var (
	svgCacheMu sync.RWMutex
	svgCache   = make(map[string]*ui.SVG, len(fallbackSVGPaths)+1)
	defaultSVG *ui.SVG
)

func buildSVGDocument(inner string) *ui.SVG {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">` + inner + `</svg>`
	return ui.MustParseSVG([]byte(doc))
}

func fallbackSVG(name string) *ui.SVG {
	svgCacheMu.RLock()
	if s, ok := svgCache[name]; ok {
		svgCacheMu.RUnlock()
		return s
	}
	svgCacheMu.RUnlock()

	svgCacheMu.Lock()
	defer svgCacheMu.Unlock()
	if s, ok := svgCache[name]; ok {
		return s
	}
	if inner, ok := fallbackSVGPaths[name]; ok {
		s := buildSVGDocument(inner)
		svgCache[name] = s
		return s
	}
	if defaultSVG == nil {
		defaultSVG = buildSVGDocument(`<circle cx="12" cy="12" r="8"/>`)
	}
	return defaultSVG
}
