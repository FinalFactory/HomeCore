package mappings

import (
	"embed"
	"encoding/json"
	"fmt"
)

//go:embed *.json
var files embed.FS

type Catalog map[string][]string

func For(year int) (Catalog, error) {
	raw, e := files.ReadFile(fmt.Sprintf("euer_%d.json", year))
	if e != nil {
		return nil, fmt.Errorf("no mapping for %d", year)
	}
	var m struct {
		Year   int
		Fields Catalog
	}
	if e = json.Unmarshal(raw, &m); e != nil || m.Year != year {
		return nil, fmt.Errorf("invalid mapping")
	}
	return m.Fields, nil
}
