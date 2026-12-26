package tether

import "embed"

const Version = "0.3.1"

//go:embed templates/*
var TemplatesFS embed.FS
