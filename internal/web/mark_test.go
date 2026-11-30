package web

import "testing"

// An omitted mark must not be read as "off": that would clear and delete the place.
func TestMarkNeedsBothMarks(t *testing.T) {
	a := newApp(t)
	a.want(200, "POST", "/api/places/mark", `{"ref":"country:IT","visited":true,"wishlist":true}`)
	before := a.want(200, "GET", "/api/export", "")
	const town = `"new":{"name":"x","country_code":"RS","lat":44,"lng":20}`
	for _, body := range []string{
		`{"ref":"country:IT"}`,
		`{"ref":"country:IT","visited":true}`,
		`{"ref":"country:IT","wishlist":false}`,
		`{"ref":"country:IT","visited":null,"wishlist":false}`,
		`{` + town + `}`,
		`{` + town + `,"visited":true}`,
		`{` + town + `,"wishlist":true}`,
	} {
		if w := a.do("POST", "/api/places/mark", body); w.Code != 400 {
			t.Errorf("%s: status %d, want 400: %s", body, w.Code, w.Body)
		}
	}
	if after := a.want(200, "GET", "/api/export", ""); after != before {
		t.Errorf("rejected requests changed the data:\n%s\n%s", before, after)
	}
}
