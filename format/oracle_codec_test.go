package format

import "github.com/fxamacker/cbor/v2"

// The independent generic encoder remains a test oracle for unchecked fixtures.
var encMode = func() cbor.EncMode {
	options := cbor.CoreDetEncOptions()
	options.NilContainers = cbor.NilContainerAsEmpty
	mode, err := options.EncMode()
	if err != nil {
		panic(err)
	}
	return mode
}()
