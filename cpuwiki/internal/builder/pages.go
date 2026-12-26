package builder

import "strings"

// Pages holds the mappings of the 22 Wikipedia pages from which the table of processors is built.
//
// The Xeon lists write their rows with Template:Cpulist, and many pages write their dates with Template:Dts. Such a
// template can change without a new revision of the page.
//
// Four more pages have tables of processors and are left out:
//   - "List of AMD Ryzen processors" includes its tables from the templates, so its revision doesn't pin them.
//   - "Template:AMD Ryzen Embedded 7000 series" has another CPU called 7700X.
//   - "List of Intel Xeon processors (Coffee Lake-based)" repeats the three Xeon E of the Core list.
//   - "Template:AMD Epyc 7003 series" has the six Milan CPUs but no launch year. The article "Epyc" shows the same
//     table and says when they were launched, so the one link of an entry shows all of it, although the article's
//     revision doesn't pin the template.
var Pages = []Page{
	{Title: "List of Intel Core desktop processors", Vendor: "intel",
		Prefixes: []string{"core-", "xeon-e-"}, FirstYear: 2015, Tables: []Table{
			coreTable("Skylake-S", column("Cores (Threads)")),
			coreTable("Kaby Lake-S", column("Cores (Threads)")),
			coreTable("Coffee Lake-S", column("Cores (Threads)")),
			coreTable("Coffee Lake-R", column("Cores (Threads)")),
			hybridCoreTable("Alder Lake-S"),
			hybridCoreTable("Raptor Lake-S"),
			hybridCoreTable("Arrow Lake-S"),
		}},
	{Title: "List of Intel Xeon processors (Haswell-based)", Vendor: "intel",
		Prefixes: []string{"xeon-e3-", "xeon-e5-"}, FirstYear: 2013, Tables: []Table{
			xeonTable("Xeon E3-12xx v3 (uniprocessor)", "Cores"),
			xeonTable("Xeon E5-16xx v3 (uniprocessor)", "Cores"),
			xeonTable("Xeon E5-26xx v3 (dual-processor)", "Cores"),
		}},
	{Title: "List of Intel Xeon processors (Ivy Bridge–based)", Vendor: "intel",
		Prefixes: []string{"xeon-e5-"}, FirstYear: 2013, Tables: []Table{
			xeonTable("Xeon E5-16xx v2 (uniprocessor)", "Cores"),
		}},
	{Title: "List of Intel Xeon processors (Broadwell-based)", Vendor: "intel",
		Prefixes: []string{"xeon-e5-"}, FirstYear: 2016, Tables: []Table{
			xeonTable("Xeon E5-16xx v4 (uniprocessor)", "Cores"),
			xeonTable("Xeon E5-26xx v4 (dual-processor)", "Cores"),
		}},
	{Title: "List of Intel Xeon processors (Skylake-based)", Vendor: "intel",
		Prefixes: []string{"xeon-e3-", "xeon-w-", "xeon-gold-"}, FirstYear: 2015, Tables: []Table{
			xeonTable("Xeon E3-12xx v5 (uniprocessor)", "Cores"),
			xeonTable("Xeon W-21xx (uniprocessor)", "Cores (threads)"),
			xeonTable("Xeon Gold (quad processor)", "Cores (threads)"),
		}},
	{Title: "List of Intel Xeon processors (Kaby Lake-based)", Vendor: "intel",
		Prefixes: []string{"xeon-e3-"}, FirstYear: 2017, Tables: []Table{
			xeonTable("Xeon E3-12xx v6 (uniprocessor)", "Cores (threads)"),
		}},
	{Title: "List of Intel Xeon processors (Cascade Lake–based)", Vendor: "intel",
		Prefixes: []string{"xeon-w-", "xeon-bronze-", "xeon-silver-", "xeon-gold-"}, FirstYear: 2019, Tables: []Table{
			xeonTable("Xeon W-22xx (uniprocessor)", "Cores (threads)"),
			xeonTable("Xeon Bronze and Silver (dual processor)", "Cores (threads)"),
			xeonTable("Xeon Gold (dual processor)", "Cores (threads)"),
		}},
	{Title: "List of Intel Xeon processors (Ice Lake-based)", Vendor: "intel",
		Prefixes: []string{"xeon-gold-"}, FirstYear: 2021, Tables: []Table{
			xeonTable("Xeon Gold (uniprocessor)", "Cores (threads)"),
			xeonTable("Xeon Gold (dual processor)", "Cores (threads)"),
		}},
	{Title: "Sapphire Rapids", Vendor: "intel",
		Prefixes: []string{"xeon-bronze-", "xeon-silver-", "xeon-gold-", "xeon-platinum-"}, Tables: []Table{
			undatedXeonTable("Sapphire Rapids-SP (Scalable Performance)", nameSapphireRapidsModel),
		}},
	{Title: "Granite Rapids", Vendor: "intel",
		Prefixes: []string{"xeon-6"}, Tables: []Table{
			undatedXeonTable("Granite Rapids-SP", nameXeon6Model),
		}},
	ryzenPage(2017, "ryzen-", "Template:AMD Ryzen 1000 series", "Branding and Model", column("Cores (threads)")),
	ryzenPage(2019, "ryzen-", "Template:AMD Ryzen 3000 series", "Branding and Model", column("Cores (threads)")),
	ryzenPage(2024, "ryzen-", "Template:AMD Ryzen 9000 Series", "Branding and Model", column("Cores (threads)")),
	ryzenPage(2020, "ryzen-", "Template:AMD Ryzen 5000 Series", "Branding and model", column("Cores (threads)")),
	ryzenPage(2022, "ryzen-", "Template:AMD Ryzen 7000 Series", "Branding and model", column("Cores (threads)")),
	ryzenPage(2023, "threadripper-", "Template:AMD Ryzen Threadripper 7000 series",
		"Branding and model", column("Cores (threads)")),
	ryzenPage(2024, "ryzen-", "Template:AMD Ryzen 8000 desktop APUs",
		"Branding and model", column("Cores (threads)", "Total")),
	epycPage(2017, "Template:AMD Epyc 7000 series", "Cores (threads)"),
	epycPage(2019, "Template:AMD Epyc 7002 series", "Cores (threads)"),
	epycPage(2022, "Template:AMD Epyc 9004 Genoa", "Cores (Threads)"),
	epycPage(2024, "Template:AMD Epyc 9005 series", "Cores (Threads)"),
	{Title: "Epyc", Vendor: "amd",
		Prefixes: []string{"epyc-"}, Tables: []Table{{
			Headings: []string{"EPYC 7003 series"},
			Template: "Template:AMD Epyc 7003 series",
			Model:    []Column{column("Model")},
			Name:     nameEpycModels,
			Cores:    []Column{column("Cores (threads)")},
		}}},
}

func column(header ...string) Column {
	return Column{Header: header}
}

// releaseDate is the date column of every table that has one.
var releaseDate = column("Release date")

// coreTable maps a table of the Core list, which gives a model's name as its branding and its number.
func coreTable(heading string, cores ...Column) Table {
	return Table{
		Headings: []string{heading},
		Model:    []Column{column("Processor branding"), column("Model")},
		Name:     nameCoreModel,
		Cores:    cores,
		Date:     &releaseDate,
	}
}

// hybridCoreTable maps a table of the Core list whose parts have P-cores and E-cores.
func hybridCoreTable(heading string) Table {
	return coreTable(heading,
		column("P-core (performance)", "Cores (Threads)"), column("E-core (efficiency)", "Cores (Threads)"))
}

// xeonTable maps a table of a Xeon list, which gives a model's full name in one cell.
func xeonTable(heading, cores string) Table {
	return Table{
		Headings: []string{heading},
		Model:    []Column{column("Model number")},
		Name:     nameXeonModel,
		Cores:    []Column{column(cores)},
		Date:     &releaseDate,
	}
}

// undatedXeonTable maps a table of a series' own page, which gives a model's number alone and no release date.
func undatedXeonTable(heading string, name func(string, []string) (string, []string)) Table {
	return Table{
		Headings: []string{heading},
		Model:    []Column{column("Model number")},
		Name:     name,
		Cores:    []Column{column("Cores (threads)")},
	}
}

// ryzenPage maps a template's page whose table gives a model's name in two columns under the same header.
func ryzenPage(firstYear int, prefix, title, header string, cores Column) Page {
	return Page{Title: title, Vendor: "amd", Prefixes: []string{prefix}, FirstYear: firstYear, Tables: []Table{{
		Model: []Column{column(header), {Header: []string{header}, Occurrence: 1}},
		Name:  nameRyzenModel,
		Cores: []Column{cores},
		Date:  &releaseDate,
	}}}
}

// epycPage maps the page of an Epyc series' template.
func epycPage(firstYear int, title, cores string) Page {
	return Page{Title: title, Vendor: "amd", Prefixes: []string{"epyc-"}, FirstYear: firstYear, Tables: []Table{{
		Model: []Column{column("Model")},
		Name:  nameEpycModels,
		Cores: []Column{column(cores)},
		Date:  &releaseDate,
	}}}
}

// oneLine joins the lines of a cell, since a page can break a name over several, such as "Ryzen\nThreadripper\nPRO".
func oneLine(cell string) string {
	return strings.Join(strings.Fields(cell), " ")
}

// nameCoreModel puts "Core i7" and "6700" together as "Core i7-6700", and "Core Ultra 7" and "265" as
// "Core Ultra 7 265".
func nameCoreModel(_ string, cells []string) (string, []string) {
	family := oneLine(cells[0])
	separator := "-"
	if strings.HasPrefix(family, "Core Ultra") {
		separator = " "
	}
	return family, []string{family + separator + oneLine(cells[1])}
}

// nameXeonModel returns the full name in the cell, such as "Xeon E5-2680 v4". The family is the name up to its last
// hyphen, or up to its last space when it has no hyphen.
func nameXeonModel(_ string, cells []string) (string, []string) {
	model := oneLine(cells[0])
	end := strings.LastIndex(model, "-")
	if end < 0 {
		end = strings.LastIndex(model, " ")
	}
	// Every row is named, also one whose cell holds a single word or nothing, which has no family.
	return model[:max(end, 0)], []string{model}
}

// nameSapphireRapidsModel puts the family of the group label in front of the number, so that "5412U" under
// "Xeon Gold (5400 and 6400)" is "Xeon Gold 5412U".
func nameSapphireRapidsModel(group string, cells []string) (string, []string) {
	family, _, _ := strings.Cut(group, "(")
	family = strings.TrimSpace(family)
	return family, []string{family + " " + oneLine(cells[0])}
}

// nameXeon6Model puts "Xeon" in front of a number of the Xeon 6 series, whose models have no metal in their names.
func nameXeon6Model(_ string, cells []string) (string, []string) {
	return "Xeon 6", []string{"Xeon " + oneLine(cells[0])}
}

// nameRyzenModel puts the two cells of a Ryzen table together: the family, such as "Ryzen 7" or
// "Ryzen Threadripper PRO", and the rest of the name. The 1000 series writes "1700X PRO", which is put in the order of
// the other series and of the providers, "PRO 1700X".
func nameRyzenModel(_ string, cells []string) (string, []string) {
	family := oneLine(cells[0])
	rest := oneLine(cells[1])
	if number, pro := strings.CutSuffix(rest, " PRO"); pro {
		rest = "PRO " + number
	}
	return family, []string{family + " " + rest}
}

// nameEpycModels reads "7402(P)" as the two models 7402 and 7402P.
func nameEpycModels(_ string, cells []string) (string, []string) {
	number, both := strings.CutSuffix(oneLine(cells[0]), "(P)")
	models := []string{"Epyc " + number}
	if both {
		models = append(models, "Epyc "+number+"P")
	}
	return "Epyc", models
}
