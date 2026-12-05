package server

import "github.com/google/jsonschema-go/jsonschema"

// listSchema pins a list property to a JSON array. The inferred schema allows
// null because a Go slice can be nil, and a client that rejects that union
// would drop the tool. Handlers return an empty list instead of null.
func listSchema[T any](prop string) *jsonschema.Schema {
	sch, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	if p, ok := sch.Properties[prop]; ok {
		p.Type = "array"
		p.Types = nil
		if !contains(sch.Required, prop) {
			sch.Required = append(sch.Required, prop)
		}
	}
	return sch
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
