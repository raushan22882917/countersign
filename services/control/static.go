package main

import (
	"net/http"

	"countersign/packages/pages"
)

func staticSite(dir string) (http.Handler, error) { return pages.Handler(dir, "") }
