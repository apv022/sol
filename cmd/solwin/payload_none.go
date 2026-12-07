//go:build !payload

package main

// embedded is empty without the payload tag: such a Sol.exe can pass commands to an installed
// Sol but refuses to install one (`make windows` builds the real thing).
func embedded() payload { return payload{} }
