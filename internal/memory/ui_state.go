package memory

import "strings"

// UIInput carries opaque rows. The transport supplies the authenticated owner.
type UIInput struct {
	Expected int64  `json:"expected,omitempty" jsonschema:"revision the caller last saw, for a conflict check"`
	Action   string `json:"action" jsonschema:"operation to run"`
	Bucket   string `json:"bucket,omitempty" jsonschema:"row bucket name"`
	Item     string `json:"item,omitempty" jsonschema:"row identifier within the bucket"`
	Payload  string `json:"payload,omitempty" jsonschema:"encrypted row payload"`
	Keep     int    `json:"keep,omitempty" jsonschema:"rows to keep when pruning"`
	After    int64  `json:"after,omitempty" jsonschema:"return only rows after this revision"`
}
type UIRow struct {
	Bucket  string `json:"bucket"`
	Item    string `json:"item"`
	Payload string `json:"payload"`
	Seq     int64  `json:"seq"`
}
type UIResult struct {
	Account string  `json:"account,omitempty"`
	Rows    []UIRow `json:"rows,omitempty"`
	Count   int     `json:"count,omitempty"`
	More    bool    `json:"more,omitempty"`
}

func (in UIInput) Write() bool {
	switch in.Action {
	case "replace", "put", "append", "delete", "clear", "insert":
		return true
	}
	return false
}
func (in UIInput) Validate() error {
	if len(in.Bucket) > 256 || len(in.Item) > 256 || strings.ContainsRune(in.Bucket+in.Item, 0) || in.After < 0 || in.Keep < 0 || in.Keep > 1000000 || len(in.Payload) > 200<<10 {
		return ErrInvalid
	}
	if in.Action != "scan" && in.Bucket == "" {
		return ErrInvalid
	}
	switch in.Action {
	case "replace":
		if in.Expected <= 0 {
			return ErrInvalid
		}
		fallthrough
	case "put", "append", "insert":
		if in.Payload == "" || in.Item == "" {
			return ErrInvalid
		}
	case "get", "delete":
		if in.Item == "" {
			return ErrInvalid
		}
	case "list", "scan", "clear", "count":
	default:
		return ErrInvalid
	}
	return nil
}
