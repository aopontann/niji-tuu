package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

// Read exactly one JSON object token by token. Unmarshalling into a map
// would lose duplicate keys, and struct decoding accepts case aliases.
func objectFields(data []byte, known ...string) map[string]json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil
		}
		for _, name := range known {
			if key != name && strings.EqualFold(key, name) {
				return nil
			}
		}
		var raw json.RawMessage
		if decoder.Decode(&raw) != nil {
			return nil
		}
		fields[key] = raw
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil
	}
	return fields
}
