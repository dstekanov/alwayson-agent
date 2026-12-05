package xray

import "errors"

// errAttrChar rejects an attribute value the server would split on comma or equals.
var errAttrChar = errors.New("x-ray attr value contains '=' or ','")
