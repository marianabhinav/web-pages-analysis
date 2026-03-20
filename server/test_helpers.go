package server

import (
	"html/template"
)

// templateMust loads templates for tests. Kept in one place to avoid duplicates.
func templateMust(glob string) *template.Template {
	t, err := template.ParseGlob(glob)
	if err != nil {
		panic(err)
	}
	return t
}
