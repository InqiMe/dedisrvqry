package tests

import (
	"errors"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/commentedcsv"
)

// The messages are all that a person has to find a mistake in a file, so each is compared as a whole. A line number
// counts every line of the file, also the comment lines and the lines inside a quoted field.
func TestReadCommentedCSVRefuses(t *testing.T) {
	cases := []struct {
		name, csv, want string
	}{
		{"an empty file", "", "test table header: EOF"},
		{"another header", "b,a\n", `test table header is ["b" "a"], want ["a" "b"]`},
		{"a row with a field too few", "# one\na,b\n1\n", "test table: record on line 3: wrong number of fields"},
		{"a row that the caller refuses", "# one\na,b\n# two\n1,2\n\"x\ny\",3\nbad,4\n",
			"test table line 7: the first field is bad"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := commentedcsv.Read(strings.NewReader(c.csv), "test table", []string{"a", "b"}, func(fields []string) error {
				if fields[0] == "bad" {
					return errors.New("the first field is bad")
				}
				return nil
			})
			if err == nil || err.Error() != c.want {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
		})
	}
}
