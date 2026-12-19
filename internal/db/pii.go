package db

import "strings"

const PIIMask = "••••"

var defaultPIIPatterns = []string{
	"password",
	"passwd",
	"pwd",
	"secret",
	"token",
	"api_key",
	"apikey",
	"private_key",
	"hash",
	"salt",
	"ssn",
	"cpf",
	"cnpj",
	"credit_card",
	"card_number",
	"cvv",
	"cvc",
	"pin_code",
}

// IsPIIColumn reports whether a column name matches sensitive PII/secret patterns.
func IsPIIColumn(colName string) bool {
	low := strings.ToLower(strings.TrimSpace(colName))
	if low == "" {
		return false
	}
	for _, pat := range defaultPIIPatterns {
		if strings.Contains(low, pat) {
			return true
		}
	}
	return false
}

// MaskRow masks PII columns in-place when maskPII is true, returning the list of masked column names.
func MaskRows(cols []string, rows []map[string]any, maskPII bool) []string {
	if !maskPII {
		return nil
	}
	var masked []string
	maskedSet := make(map[string]bool)
	for _, c := range cols {
		if IsPIIColumn(c) {
			masked = append(masked, c)
			maskedSet[c] = true
		}
	}
	if len(masked) == 0 {
		return nil
	}
	for _, row := range rows {
		for col := range maskedSet {
			if v, ok := row[col]; ok && v != nil {
				row[col] = PIIMask
			}
		}
	}
	return masked
}
