package covid

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestDecodeSummary(t *testing.T) {
	tests := []struct {
		name string
		body string
		want summary
	}{
		{
			name: "age boundaries",
			body: `{"Data":[{"Age":-1},{"Age":0},{"Age":null},{},{"Age":1},{"Age":30},{"Age":31},{"Age":60},{"Age":61}]}`,
			want: summary{Province: map[string]int{}, AgeGroup: map[string]int{"N/A": 4, "0-30": 2, "31-60": 2, "61+": 1}},
		},
		{
			name: "incomplete provinces still contribute ages",
			body: `{"Data":[
                {"ProvinceId":0,"Province":"เลย","Age":10},
                {"ProvinceId":0,"Province":"เลย","Age":10},
                {"ProvinceId":null,"Province":"เลย","Age":10},
                {"ProvinceId":1,"Province":null,"Age":10},
                {"ProvinceId":2,"Province":"","Age":10}
            ]}`,
			want: summary{Province: map[string]int{"เลย": 2, "": 1}, AgeGroup: map[string]int{"0-30": 5}},
		},
		{
			name: "last name per ID and shared display name",
			body: `{"Data":[
                {"ProvinceId":1,"Province":"old"},
                {"ProvinceId":1,"Province":"new"},
                {"ProvinceId":2,"Province":"new"},
                {"ProvinceId":1,"Province":null}
            ]}`,
			want: summary{Province: map[string]int{"new": 3}, AgeGroup: map[string]int{"N/A": 4}},
		},
		{
			name: "exact names only",
			body: `{"Data":[{"Age":30,"age":61,"Province":"Mae","province":"other","ProvinceId":1,"provinceId":null}],"data":[]}`,
			want: summary{Province: map[string]int{"Mae": 1}, AgeGroup: map[string]int{"0-30": 1}},
		},
		{
			name: "additional record fields cannot replace case attributes",
			body: `{"Data":[{"Age":30,"age":61,"Province":"Mae","province":"other","ProvinceId":1,"provinceId":null}]}`,
			want: summary{Province: map[string]int{"Mae": 1}, AgeGroup: map[string]int{"0-30": 1}},
		},
		{
			name: "records have independent optional fields",
			body: `{"Data":[{"Age":55,"ProvinceId":1,"Province":"Loei"},{},{"Age":null,"Province":null,"ProvinceId":3}]}`,
			want: summary{Province: map[string]int{"Loei": 1}, AgeGroup: map[string]int{"31-60": 1, "N/A": 2}},
		},
		{
			name: "empty array",
			body: `{"Data":[]}`,
			want: summary{Province: map[string]int{}, AgeGroup: map[string]int{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeSummary(strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("decodeSummary(%s) failed: %v", tt.name, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("decodeSummary(%s) mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

func TestDecodeSummaryInvalid(t *testing.T) {
	for _, body := range []string{
		`{`, `null`, `{}`, `{"Data":null}`, `{"Data":{}}`, `{"Data":[null]}`,
		`{"data":[]}`, `{"Data":[],"Data":[]}`, `{"Data":[{},{"Age":31,"Age":null}]}`,
		`{"Data":[{"Age":1,"\u0041ge":2}]}`, `{"Data":[{"Province":"\ud800"}]}`,
		`{"Data":[{"Age":20},false]}`, `{"Data":[{"Age":1.5}]}`, `{"Data":[{"Province":2}]}`,
		`{"Data":[{"ProvinceId":"1"}]}`, `{"Data":[{"Age":10},`, `{"Data":[{}]`,
		`{"Data":[{"Age":"31"}]}`, `{"Data":[]} {}`, "{\"Data\":[{\"Province\":\"\xff\"}]}",
	} {
		if got, err := decodeSummary(strings.NewReader(body)); err == nil {
			t.Errorf("decodeSummary(%q) = %v, want error", body, got)
		}
	}
}
