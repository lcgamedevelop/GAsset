package rendering

const (
	DocumentMindMap  = "document.mindmap"
	DocumentClass    = "document.class"
	DocumentArtboard = "document.artboard"
)

var documentIcons = map[string]string{
	DocumentMindMap:  `<path d="M8 12h4m0 0V6h4m-4 6v6h4"/><circle cx="5.5" cy="12" r="2.5"/><circle cx="18.5" cy="6" r="2.5"/><circle cx="18.5" cy="18" r="2.5"/>`,
	DocumentClass:    `<rect x="7" y="2.7" width="10" height="6" rx="1.2"/><path d="M7 5.5h10M12 8.7v3.8M6 14.5v-2h12v2"/><rect x="2.5" y="14.5" width="7" height="6.8" rx="1.1"/><rect x="14.5" y="14.5" width="7" height="6.8" rx="1.1"/><path d="M2.5 17.5h7m5 0h7"/>`,
	DocumentArtboard: `<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 8.7h18M8.5 8.7V20m3.5-7h5.5m-5.5 3.5h5.5"/>`,
}

// DocumentIcon returns a themeable outline in a 24-unit SVG view box.
func DocumentIcon(name string) string {
	if path := documentIcons[name]; path != "" {
		return `<g fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` + path + `</g>`
	}
	return ""
}
