package config

import "testing"

func TestAutoMigrateRequiresExplicitTrue(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "unset", value: "", want: false},
		{name: "false", value: "false", want: false},
		{name: "true", value: "true", want: true},
		{name: "uppercase is rejected", value: "TRUE", want: false},
		{name: "numeric is rejected", value: "1", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DB_AUTO_MIGRATE", tc.value)
			if got := AutoMigrate(); got != tc.want {
				t.Fatalf("AutoMigrate() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAutoSeedRequiresExplicitTrue(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "unset", value: "", want: false},
		{name: "false", value: "false", want: false},
		{name: "true", value: "true", want: true},
		{name: "uppercase is rejected", value: "TRUE", want: false},
		{name: "numeric is rejected", value: "1", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DB_AUTO_SEED", tc.value)
			if got := AutoSeed(); got != tc.want {
				t.Fatalf("AutoSeed() = %v, want %v", got, tc.want)
			}
		})
	}
}
