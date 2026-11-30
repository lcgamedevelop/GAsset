package rendering

const (
	TreeDisclosureClosed = "tree-disclosure-closed"
	TreeDisclosureOpen   = "tree-disclosure-open"
	TreeFolderClosed     = "tree-folder-closed"
	TreeFolderOpen       = "tree-folder-open"
)

const treeFolderPath = `<path fill="currentColor" fill-opacity=".36" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="`

var fileTreeIcons = map[string]string{
	TreeDisclosureClosed: `<path fill="currentColor" d="M8 5l9 7-9 7Z"/>`,
	TreeDisclosureOpen:   `<path fill="currentColor" d="M5 8h14l-7 9Z"/>`,
	TreeFolderClosed:     treeFolderPath + `M3.5 7a2 2 0 0 1 2-2h4l2.5 2.5H19a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5.5a2 2 0 0 1-2-2Z"/>`,
	TreeFolderOpen:       treeFolderPath + `M3.5 18.5V7a2 2 0 0 1 2-2h4l2.5 2.5H18a2 2 0 0 1 2 2v2M3.5 18.5l2.8-7h15.2l-2.6 7.7a2 2 0 0 1-1.9 1.3H5.4a1.9 1.9 0 0 1-1.9-2Z"/>`,
}

// FileTreeIcon returns themeable artwork in a 24-unit SVG view box.
func FileTreeIcon(name string) string {
	return fileTreeIcons[name]
}
