// Package covid serves case counts by province and age group.
package covid

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
)

type summary struct {
	Province map[string]int
	AgeGroup map[string]int
}

type record struct {
	Age        int
	ProvinceID *int `json:"ProvinceId"`
	Province   *string
}

type province struct {
	name  string
	count int
}

type caseCounts struct {
	byID map[int]province
	ages map[string]int
}

// UnmarshalJSONFrom counts the Data array without retaining individual records.
func (c *caseCounts) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if token.Kind() != jsontext.KindBeginArray {
		return errors.New("expected an array of cases")
	}

	*c = caseCounts{byID: make(map[int]province), ages: make(map[string]int)}
	var item record
	for dec.PeekKind() != jsontext.KindEndArray {
		if dec.PeekKind() == jsontext.KindNull {
			return errors.New("null case")
		}
		// Unmarshal merges objects. Clear absent fields before reusing the record.
		item = record{}
		if err := json.UnmarshalDecode(dec, &item); err != nil {
			return err
		}
		c.add(item)
	}
	_, err = dec.ReadToken()
	return err
}

func (c *caseCounts) add(r record) {
	c.ages[ageGroup(r.Age)]++
	if r.ProvinceID == nil || r.Province == nil {
		return
	}

	// The last complete record supplies the display name for this ID.
	id := *r.ProvinceID
	c.byID[id] = province{name: *r.Province, count: c.byID[id].count + 1}
}

var errMissingCases = errors.New("missing case array")

func decodeSummary(r io.Reader) (summary, error) {
	var feed struct{ Data *caseCounts }
	if err := json.UnmarshalRead(r, &feed); err != nil {
		return summary{}, err
	}
	if feed.Data == nil {
		return summary{}, errMissingCases
	}

	counts := make(map[string]int, len(feed.Data.byID))
	for _, p := range feed.Data.byID {
		counts[p.name] += p.count
	}
	return summary{Province: counts, AgeGroup: feed.Data.ages}, nil
}

func ageGroup(age int) string {
	switch {
	case age <= 0:
		return "N/A"
	case age <= 30:
		return "0-30"
	case age <= 60:
		return "31-60"
	default:
		return "61+"
	}
}
