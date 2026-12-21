package tools

import "testing"

func TestCheckArgsRefusesOptionBeforeSubcommand(t *testing.T) {
	rest := map[string]bool{"stocks": true}
	refused := [][]string{
		{"ws", "replay", "/etc/hosts"},
		{"ws", "--speed=2", "replay", "/etc/hosts"}, // cobra skips --speed=2 and runs `ws replay`
		{"ws", "-x", "replay", "/etc/hosts"},
		{"files", "--x=1", "download", "stocks", "trades"},
		{"api", "--limit=1", "search", "bars"},
		{"stocks", "--limit=1", "bars", "AAPL"},
		{"--profile", "x", "stocks", "bars"},
	}
	for _, argv := range refused {
		if checkArgs(argv, rest) == nil {
			t.Errorf("checkArgs(%q) = nil, want a refusal", argv)
		}
	}
	allowed := [][]string{
		{"ws", "stocks", "trades", "AAPL"},
		{"files", "ls", "stocks"},
		{"api", "search", "bars"},
		{"stocks", "bars", "AAPL", "--limit", "1"},
		{"chart", "AAPL", "--sma", "50"}, // not a group: options can come first
		{"quote", "--fields=price", "AAPL"},
	}
	for _, argv := range allowed {
		if err := checkArgs(argv, rest); err != nil {
			t.Errorf("checkArgs(%q) = %v, want nil", argv, err)
		}
	}
}
