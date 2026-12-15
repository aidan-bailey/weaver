//go:build !unix

package gitmirror

// accessWritable answers true where there is no access(2): a push into an
// unwritable directory then fails inside git instead.
func accessWritable(string) bool { return true }
