package tether

import "embed"

const Version = "0.3.3"

//go:embed templates/*
var TemplatesFS embed.FS
