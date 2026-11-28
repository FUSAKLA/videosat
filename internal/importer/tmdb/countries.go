package tmdb

import "strings"

// countryNames are the Czech names of the countries that TMDB gives as ISO 3166-1 codes (the common ones; an unknown code is kept as it is).
var countryNames = map[string]string{
	"CZ": "Česko", "SK": "Slovensko", "CS": "Československo", "SU": "Sovětský svaz", "YU": "Jugoslávie", "DD": "Východní Německo",
	"US": "USA", "GB": "Velká Británie", "DE": "Německo", "FR": "Francie", "IT": "Itálie", "ES": "Španělsko", "PT": "Portugalsko",
	"JP": "Japonsko", "KR": "Jižní Korea", "CN": "Čína", "HK": "Hongkong", "TW": "Tchaj-wan", "IN": "Indie", "TH": "Thajsko",
	"RU": "Rusko", "UA": "Ukrajina", "PL": "Polsko", "HU": "Maďarsko", "RO": "Rumunsko", "BG": "Bulharsko", "HR": "Chorvatsko",
	"RS": "Srbsko", "SI": "Slovinsko", "AT": "Rakousko", "CH": "Švýcarsko", "BE": "Belgie", "NL": "Nizozemsko", "LU": "Lucembursko",
	"SE": "Švédsko", "NO": "Norsko", "DK": "Dánsko", "FI": "Finsko", "IS": "Island", "IE": "Irsko", "EE": "Estonsko", "LV": "Lotyšsko",
	"LT": "Litva", "GR": "Řecko", "TR": "Turecko", "IL": "Izrael", "IR": "Írán", "EG": "Egypt", "ZA": "Jižní Afrika",
	"CA": "Kanada", "MX": "Mexiko", "BR": "Brazílie", "AR": "Argentina", "CL": "Chile", "CO": "Kolumbie", "CU": "Kuba",
	"AU": "Austrálie", "NZ": "Nový Zéland", "VN": "Vietnam", "ID": "Indonésie", "PH": "Filipíny", "MY": "Malajsie", "SG": "Singapur",
}

// CountryNames turns the ISO codes of the countries of origin into Czech names separated by commas ("CZ", "SK" -> "Česko, Slovensko").
func CountryNames(codes []string) string {
	var out []string
	seen := map[string]bool{}
	for _, c := range codes {
		c = strings.ToUpper(strings.TrimSpace(c))
		name := countryNames[c]
		if name == "" {
			name = c
		}
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return strings.Join(out, ", ")
}
