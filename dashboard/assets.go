package dashboard

import "embed"

// StaticFS embeds the Reapers Arsenal tactical web dashboard assets
// directly into the single binary.
//
//go:embed static/*
var StaticFS embed.FS
