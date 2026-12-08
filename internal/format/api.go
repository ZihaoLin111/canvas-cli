package format

import (
	"bytes"
	"encoding/json"
	"io"
)

func WriteAPI(w io.Writer, value json.RawMessage, compact bool) error {
	var output bytes.Buffer
	var err error
	if compact {
		err = json.Compact(&output, value)
	} else {
		err = json.Indent(&output, bytes.TrimSpace(value), "", "  ")
	}
	if err != nil {
		return err
	}
	output.WriteByte('\n')
	_, err = w.Write(output.Bytes())
	return err
}
