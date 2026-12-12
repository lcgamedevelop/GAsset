package library

import (
	"bufio"
	"io"
	"os"
	"path"
	"slices"
	"strings"
)

type ignorePattern struct {
	pattern   string
	parts     []string
	reinclude bool
	directory bool
}

func parseIgnore(pattern string) (ignorePattern, bool) {
	for strings.HasSuffix(pattern, " ") {
		escapes := 0
		for at := len(pattern) - 2; at >= 0 && pattern[at] == '\\'; at-- {
			escapes++
		}
		if escapes%2 != 0 {
			break
		}
		pattern = pattern[:len(pattern)-1]
	}
	if pattern == "" || pattern[0] == '#' {
		return ignorePattern{}, false
	}
	result := ignorePattern{reinclude: strings.HasPrefix(pattern, "!"), directory: strings.HasSuffix(pattern, "/")}
	pattern = strings.TrimSuffix(strings.TrimPrefix(pattern, "!"), "/")
	if strings.Contains(pattern, "/") {
		result.parts = strings.Split(strings.TrimPrefix(pattern, "/"), "/")
	}
	result.pattern = pattern
	return result, pattern != ""
}

func parseIgnores(patterns []string) []ignorePattern {
	var result []ignorePattern
	for _, text := range patterns {
		if pattern, valid := parseIgnore(text); valid {
			result = append(result, pattern)
		}
	}
	return result
}

func ignoreComponent(pattern, name string) bool {
	if !strings.ContainsAny(pattern, `*?[\`) {
		return pattern == name
	}
	if strings.Contains(pattern, "[!") {
		pattern = strings.ReplaceAll(pattern, "[!", "[^")
	}
	matched, _ := path.Match(pattern, name)
	return matched
}

func (rule ignorePattern) matches(relative string, directory bool) bool {
	if rule.directory && !directory {
		return false
	}
	if rule.parts == nil {
		return ignoreComponent(rule.pattern, path.Base(relative))
	}
	names := strings.Split(relative, "/")
	// A globstar permits zero or more complete path components. The final
	// globstar matches descendants of its preceding name.
	var catchAll int
	for _, part := range rule.parts {
		if part == "**" {
			catchAll++
		}
	}
	if catchAll == 0 {
		if len(names) != len(rule.parts) {
			return false
		}
		for index, part := range rule.parts {
			if !ignoreComponent(part, names[index]) {
				return false
			}
		}
		return true
	}
	positions := make([]bool, len(names)+1)
	positions[0] = true
	for index, part := range rule.parts {
		if part == "**" {
			if index == len(rule.parts)-1 {
				return slices.Contains(positions[:len(names)], true)
			}
			for i := 0; i < len(names); i++ {
				if positions[i] {
					positions[i+1] = true
				}
			}
			continue
		}
		for i := len(names) - 1; i >= 0; i-- {
			positions[i+1] = positions[i] && ignoreComponent(part, names[i])
		}
		positions[0] = false
	}
	return positions[len(names)]
}

type ignoreScan struct {
	root        *os.Root
	useGit      bool
	platform    []ignorePattern
	git         map[string][]ignorePattern
	global      []ignorePattern
	workspace   []ignorePattern
	directories map[string][]ignorePattern
	exact       map[string]bool
}

func newIgnoreScan(root *os.Root, rootID string, global GlobalIgnores, workspace WorkspaceIgnores) *ignoreScan {
	scan := &ignoreScan{
		root: root, useGit: global.UseGitIgnore, platform: parseIgnores(platformIgnorePatterns()),
		global: parseIgnores(global.Patterns), git: make(map[string][]ignorePattern),
		directories: make(map[string][]ignorePattern), exact: make(map[string]bool),
	}
	for _, row := range workspace.Patterns {
		switch pattern, ok := parseIgnore(row.Pattern); {
		case !ok:
		case row.RootID == "":
			scan.workspace = append(scan.workspace, pattern)
		case row.RootID == rootID:
			scan.directories[row.Directory] = append(scan.directories[row.Directory], pattern)
		}
	}
	for _, row := range workspace.Paths {
		if row.RootID == rootID {
			scan.exact[row.Path] = true
		}
	}
	return scan
}

func (s *ignoreScan) gitPatterns(directory string) []ignorePattern {
	if rules, cached := s.git[directory]; cached {
		return rules
	}
	// Files and caches can change between inspection and opening. Keep every
	// read root-relative, ignore symlinks and cap both the file and its lines.
	name := path.Join(directory, ".gitignore")
	s.git[directory] = nil
	info, err := s.root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 100<<20 {
		return nil
	}
	file, err := s.root.Open(name)
	if err != nil {
		return nil
	}
	defer file.Close()
	reader := bufio.NewReader(io.LimitReader(file, 100<<20))
	first := true
	for {
		line, prefix, err := reader.ReadLine()
		tooLong := prefix
		for prefix && err == nil {
			_, prefix, err = reader.ReadLine()
		}
		if !tooLong {
			text := string(line)
			if first {
				text = strings.TrimPrefix(text, "\ufeff")
			}
			if validIgnorePattern(text) {
				if rule, ok := parseIgnore(text); ok {
					s.git[directory] = append(s.git[directory], rule)
				}
			}
		}
		if err != nil {
			break
		}
		first = false
	}
	return s.git[directory]
}

func hardIgnored(name string) bool {
	return name == ".git" || name == ".svn" || name == ".gasset" || strings.HasPrefix(name, ".gasset-")
}

func (s *ignoreScan) entryIgnored(relative string, directory bool) bool {
	if hardIgnored(path.Base(relative)) || s.exact[relative] {
		return true
	}
	ignored := false
	apply := func(rules []ignorePattern, name string) {
		for _, rule := range rules {
			if rule.matches(name, directory) {
				ignored = !rule.reinclude
			}
		}
	}
	apply(s.platform, relative)
	if s.useGit {
		eachIgnoreDirectory(relative, func(base, name string) { apply(s.gitPatterns(base), name) })
	}
	apply(s.global, relative)
	apply(s.workspace, relative)
	if len(s.directories) > 0 {
		eachIgnoreDirectory(relative, func(base, name string) { apply(s.directories[base], name) })
	}
	return ignored
}

func eachIgnoreDirectory(relative string, use func(base, relative string)) {
	use("", relative)
	for at := strings.IndexByte(relative, '/'); at >= 0; {
		use(relative[:at], relative[at+1:])
		next := strings.IndexByte(relative[at+1:], '/')
		if next < 0 {
			break
		}
		at += next + 1
	}
}

func (s *ignoreScan) ignoredAncestor(directory string) string {
	if directory == "." {
		return ""
	}
	ignored := ""
	eachIgnoreDirectory(directory+"/", func(base, _ string) {
		if ignored == "" && base != "" && s.entryIgnored(base, true) {
			ignored = base
		}
	})
	return ignored
}
