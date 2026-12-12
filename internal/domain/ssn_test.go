package domain

import "testing"

func TestMaskSocialSecurityNumbers(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"SSDI page", "Number: 123-45-6789; Issue State: Ohio; Issue Date: Before 1951",
			"Number: ***-**-6789; Issue State: Ohio; Issue Date: Before 1951"},
		{"alone", "123-45-6789", "***-**-6789"},
		{"two numbers", "123-45-6789 and (987-65-4321).", "***-**-6789 and (***-**-4321)."},
		{"hyphenated label", "SSN-123-45-6789", "SSN-***-**-6789"},
		{"hyphenated suffix", "123-45-6789-A", "***-**-6789-A"},
		{"trailing hyphen", "Numbers: 123-45-6789- Ohio", "Numbers: ***-**-6789- Ohio"},
		{"empty", "", ""},
		{"no number", "Page 12, line 4", "Page 12, line 4"},
		// Counter-examples: other identifiers that resemble the pattern.
		{"phone number", "Tel. 555-123-4567", "Tel. 555-123-4567"},
		{"phone with area code", "1-555-12-4567", "1-555-12-4567"},
		{"longer certificate number", "Cert. 1123-45-67890", "Cert. 1123-45-67890"},
		{"certificate with numeric prefix", "No. 1-123-45-6789", "No. 1-123-45-6789"},
		{"certificate with numeric suffix", "No. 123-45-6789-01", "No. 123-45-6789-01"},
		{"certificate with letter prefix", "B123-45-6789", "B123-45-6789"},
		{"unhyphenated", "SSN 123456789", "SSN 123456789"},
		{"spaced", "123 45 6789", "123 45 6789"},
		{"date", "1920-01-15", "1920-01-15"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MaskSocialSecurityNumbers(tt.in); got != tt.want {
				t.Errorf("MaskSocialSecurityNumbers(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// Encoding escapes a newline as \n and < as <, so a number after one
// touches a letter in the JSON text; it must still be masked (#1827).
func TestMaskSocialSecurityNumbersInJSON(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"after an escaped newline", `{"number":"Number:\n123-45-6789"}`, `{"number":"Number:\n***-**-6789"}`},
		{"between escaped angle brackets", `{"a":"\u003c123-45-6789\u003e"}`, `{"a":"\u003c***-**-6789\u003e"}`},
		{"nested list", `[{"n":"x\t123-45-6789"},"987-65-4321"]`, `[{"n":"x\t***-**-6789"},"***-**-4321"]`},
		{"number values kept", `{"n":12345678901234567890,"s":"123-45-6789"}`, `{"n":12345678901234567890,"s":"***-**-6789"}`},
		{"plain text", "Number: 123-45-6789", "Number: ***-**-6789"},
		{"not an object", `"123-45-6789"`, `"***-**-6789"`},
		{"trailing text", `{"a":"x"} 123-45-6789`, `{"a":"x"} ***-**-6789`},
		{"no number", `{"a":"\n"}`, `{"a":"\n"}`},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MaskSocialSecurityNumbersInJSON(tt.in); got != tt.want {
				t.Errorf("MaskSocialSecurityNumbersInJSON(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
