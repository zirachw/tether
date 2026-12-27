package tether

import "embed"

const Version = "0.3.5"

//go:embed templates/*
var TemplatesFS embed.FS
