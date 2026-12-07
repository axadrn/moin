package terminal

import (
	"strings"
	"testing"
)

// Columns line up under the header; with a width the last one is cut.
func TestTable(t *testing.T) {
	rows := [][]string{{"web-1", "shop", "https://shop.example.com"}, {"db", "crm", ""}}
	for _, test := range []struct {
		header []string
		width  int
		want   string
	}{
		{[]string{"SERVER", "APP", "DOMAIN"}, 0, "SERVER   APP    DOMAIN\nweb-1    shop   https://shop.example.com\ndb       crm    "},
		{nil, 0, "web-1   shop   https://shop.example.com\ndb      crm    "},
		{nil, 30, "web-1   shop   https://shop.e…\ndb      crm    "},
	} {
		if got := plain(Table(test.header, rows, test.width)); got != test.want {
			t.Errorf("Table(%v, %d) =\n%s\nwant\n%s", test.header, test.width, strings.ReplaceAll(got, " ", "·"), strings.ReplaceAll(test.want, " ", "·"))
		}
	}
}
