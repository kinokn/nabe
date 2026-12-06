package thirdparty

import _ "embed"

//go:embed dependencies.lock
var Lock []byte
