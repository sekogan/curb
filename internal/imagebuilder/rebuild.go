package imagebuilder

// RebuildLevel says from which layer up a start rebuilds the images.
type RebuildLevel int

const (
	// NoRebuild builds only missing and stale images.
	NoRebuild RebuildLevel = iota
	// RebuildTool rebuilds the tool image without cache.
	RebuildTool
	// RebuildCommon also rebuilds the common image without cache.
	RebuildCommon
	// RebuildBase also pulls the base image again.
	RebuildBase
)
