package tests

import (
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/cputable"
)

const cputableHeader = "key,vendor,family,model,year,cores_per_socket,threads_per_socket,source_page,revision\n"

func TestLoadCPUTable(t *testing.T) {
	csv := "# A comment line before the header.\n" + cputableHeader +
		"core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page,1\n" +
		"# A comment between rows.\n" +
		"epyc-7402,amd,EPYC,EPYC 7402,2000,1,2,test page,2\n"
	table, err := cputable.Load(strings.NewReader(csv))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	entry, ok := table.Lookup("epyc-7402")
	want := cputable.Entry{Key: "epyc-7402", Vendor: "amd", Family: "EPYC", Model: "EPYC 7402", Year: 2000,
		CoresPerSocket: 1, ThreadsPerSocket: 2, SourcePage: "test page", Revision: 2}
	if !ok || entry != want {
		t.Errorf("Lookup(epyc-7402) = %+v, %v; want %+v", entry, ok, want)
	}
	if _, ok := table.Lookup("epyc-7401"); ok {
		t.Error("Lookup found a key that is not in the table")
	}
	if entries := table.Entries(); len(entries) != 2 || entries[0].Key != "core-i7-6700" {
		t.Errorf("Entries() = %+v, want the two rows in file order", entries)
	}
	changed := table.Entries()
	changed[0].Key = "changed"
	if entry, ok := table.Lookup("core-i7-6700"); !ok || entry.Key != "core-i7-6700" {
		t.Errorf("Lookup after changing a returned slice = %+v, %v; want the original", entry, ok)
	}
	if entries := table.Entries(); entries[0].Key != "core-i7-6700" {
		t.Errorf("Entries() after changing a returned slice starts with %q, want the original", entries[0].Key)
	}
}

func TestLoadCPUTableRejects(t *testing.T) {
	cases := []struct {
		name, csv, wantInError string
	}{
		{"wrong header", "key,vendor,family,year,model,cores_per_socket,threads_per_socket,source_page,revision\n", "header"},
		{"repeated key", cputableHeader +
			"core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page,1\n" +
			"core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page,1\n", "appears twice"},
		{"year not a number", cputableHeader + "core-i7-6700,intel,Core i7,Core i7-6700,soon,1,2,test page,1\n", "year"},
		{"revision not a number", cputableHeader + "core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page,latest\n", "revision"},
		{"missing column", cputableHeader + "core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page\n", "fields"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := cputable.Load(strings.NewReader(c.csv))
			if err == nil || !strings.Contains(err.Error(), c.wantInError) {
				t.Fatalf("error = %v, want one mentioning %q", err, c.wantInError)
			}
		})
	}
}
