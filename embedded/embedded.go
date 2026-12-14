package embedded

import "embed"

//go:embed assets/* templates/* templates/*/* site/* site/workflows/*
var Content embed.FS
