//go:build webui && !nodynamic

package webui

// The WebP encoder looks for a system library unless it is built with "nodynamic". That makes the
// binary need a dynamic linker, which the container image does not have. So a real build without the
// tag does not compile.
var _ = add_the_build_tag_nodynamic
