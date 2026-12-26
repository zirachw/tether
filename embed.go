package tether

import "embed"

const Version = "0.3.0"

//go:embed templates/*
var TemplatesFS embed.FS
