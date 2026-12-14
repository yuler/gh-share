package embedded

import "embed"

//go:embed assets/* templates/* templates/*/*
var Content embed.FS
