package firewallmgr

import "encoding/json"

func jsonDecoder(b []byte, v any) error {
	return json.Unmarshal(b, v)
}
