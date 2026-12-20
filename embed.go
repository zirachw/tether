package tether

import "embed"

const Version = "0.1.0"

//go:embed templates/*
var TemplatesFS embed.FS
