package build

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// scriptTag matches an empty <script ...></script> element; entryAttrs then
// decides whether it is an entry module.
var scriptTag = regexp.MustCompile(`(?is)<script\b([^>]*)>\s*</script>`)

// attr matches name="value" and name='value' inside a tag.
var attr = regexp.MustCompile(`([A-Za-z][\w-]*)\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// rootURL matches src/href attributes that point at the site root, such as
// href="/favicon.svg", but not protocol-relative URLs ("//cdn..."). srcset and
// poster are not rewritten yet.
var rootURL = regexp.MustCompile(`\b(src|href)(\s*=\s*)(["'])/([^/"'][^"']*)?(["'])`)

// entry is a local module script of index.html.
type entry struct {
	tag  string // the original <script> tag
	path string // the source file, relative to the project, slash-separated
	js   string // built files, relative to the output directory
	css  string
}

// findEntries returns the local module scripts of an HTML document, whatever
// the order of their attributes. Script tags inside HTML comments are not
// told apart and count too.
func findEntries(html string) ([]*entry, error) {
	var es []*entry
	for _, m := range scriptTag.FindAllStringSubmatch(html, -1) {
		attrs := map[string]string{}
		for _, a := range attr.FindAllStringSubmatch(m[1], -1) {
			attrs[strings.ToLower(a[1])] = a[2] + a[3]
		}
		src := attrs["src"]
		if attrs["type"] != "module" || src == "" || strings.Contains(src, "://") || strings.HasPrefix(src, "//") {
			continue
		}
		// "/src/main.tsx" and "./src/main.tsx" both name src/main.tsx, which
		// is how esbuild's metafile reports the entry point.
		p := path.Clean(strings.TrimPrefix(src, "/"))
		es = append(es, &entry{tag: m[0], path: p})
	}
	if len(es) == 0 {
		return nil, fmt.Errorf(`index.html has no entry point; add <script type="module" src="/src/main.tsx"></script>`)
	}
	return es, nil
}

// rewriteHTML replaces each entry script with its built JS and CSS, and moves
// root-relative URLs under base, which starts and ends with "/".
func rewriteHTML(html, base string, entries []*entry) string {
	// Swap the entry tags for placeholders first, so that the root URL
	// rewrite below does not touch them.
	placeholder := func(i int) string { return fmt.Sprintf("<!--gofront-entry-%d-->", i) }
	for i, e := range entries {
		html = strings.Replace(html, e.tag, placeholder(i), 1)
	}
	html = rootURL.ReplaceAllStringFunc(html, func(m string) string {
		s := rootURL.FindStringSubmatch(m)
		return s[1] + s[2] + s[3] + base + s[4] + s[5]
	})

	var css strings.Builder
	for i, e := range entries {
		tag := "" // no output: dev after a failed first build
		if e.js != "" {
			tag = fmt.Sprintf(`<script type="module" crossorigin src="%s%s"></script>`, base, e.js)
		}
		html = strings.Replace(html, placeholder(i), tag, 1)
		if e.css != "" {
			fmt.Fprintf(&css, `<link rel="stylesheet" crossorigin href="%s%s">`, base, e.css)
		}
	}
	if css.Len() > 0 {
		if i := strings.Index(html, "</head>"); i >= 0 {
			// Insert on its own line before </head>, with the same indentation.
			lineStart := strings.TrimRight(html[:i], " \t")
			indent := html[len(lineStart):i]
			html = lineStart + indent + css.String() + "\n" + indent + html[i:]
		} else {
			html = css.String() + html
		}
	}
	return html
}
