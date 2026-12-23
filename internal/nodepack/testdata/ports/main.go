//go:build wasip1

// Command ports is the test fixture for a pack with several output ports: the
// SDK's examples have one each, so sdk.MainPorts and payload references have no
// example to be run from.
//
// Every item goes to the port its "port" field names, with a payload the pack
// wrote where the item carried one. An item that names neither port is dropped,
// which is how a test gets an answer with nothing in it.
package main

import (
	"bytes"
	"fmt"

	sdk "github.com/kilaslab/kilas-flow/pkg/sdk"
)

func run(call sdk.Call) ([][]sdk.Item, error) {
	ports := make([][]sdk.Item, 2)
	for _, item := range call.Items {
		out := sdk.Item{JSON: item.JSON}
		if ref, found := item.Binary["data"]; found {
			contents, err := sdk.ReadBinary(ref)
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", ref.FileName, err)
			}
			written, err := sdk.WriteBinary("upper-"+ref.FileName, ref.MediaType, bytes.ToUpper(contents))
			if err != nil {
				return nil, fmt.Errorf("writing the copy: %w", err)
			}
			out.Binary = map[string]sdk.BinaryRef{"data": ref, "upper": written}
		}
		switch item.JSON["port"] {
		case "main":
			ports[0] = append(ports[0], out)
		case "rest":
			ports[1] = append(ports[1], out)
		}
	}
	return ports, nil
}

func main() { sdk.MainPorts(run) }
