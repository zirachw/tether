package tether

import "embed"

const Version = "0.3.4"

//go:embed templates/*
var TemplatesFS embed.FS
