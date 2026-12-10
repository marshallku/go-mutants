package runner

import "testing"

func TestQuoteExecField(t *testing.T) {
	tests := []struct {
		field   string
		want    string
		wantErr bool
	}{
		{field: "/usr/local/bin/go-mutants", want: "/usr/local/bin/go-mutants"},
		{field: "/home/a b/go-mutants", want: "'/home/a b/go-mutants'"},
		{field: `/home/"ab"/go-mutants`, want: `'/home/"ab"/go-mutants'`},
		{field: "/home/o'neil/go-mutants", want: `"/home/o'neil/go-mutants"`},
		{field: `/home/o'neil/"ab"/go-mutants`, wantErr: true},
	}
	for _, tt := range tests {
		got, err := quoteExecField(tt.field)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("quoteExecField(%q) = %q, %v; want %q, error %t", tt.field, got, err, tt.want, tt.wantErr)
		}
	}
}
