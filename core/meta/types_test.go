package meta

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

// The three shapes an argument takes in Mojang's files.
const argumentsJSON = `{
  "game": [
    "--username", "${auth_player_name}",
    {"rules": [{"action": "allow", "features": {"is_demo_user": true}}], "value": "--demo"},
    {"rules": [{"action": "allow", "features": {"has_custom_resolution": true}}],
     "value": ["--width", "${resolution_width}", "--height", "${resolution_height}"]}
  ],
  "jvm": [
    {"rules": [{"action": "allow", "os": {"name": "osx"}}], "value": ["-XstartOnFirstThread"]},
    {"rules": [{"action": "allow", "os": {"arch": "x86"}}], "value": "-Xss1M"},
    "-cp", "${classpath}"
  ]
}`

func TestArgumentShapes(t *testing.T) {
	var a Arguments
	if err := json.Unmarshal([]byte(argumentsJSON), &a); err != nil {
		t.Fatal(err)
	}
	if len(a.Game) != 4 || len(a.JVM) != 4 {
		t.Fatalf("got %d game and %d jvm arguments", len(a.Game), len(a.JVM))
	}
	if !slices.Equal(a.Game[1].Value, []string{"${auth_player_name}"}) || a.Game[1].Rules != nil {
		t.Errorf("plain string argument: %+v", a.Game[1])
	}
	demo := a.Game[2]
	if !slices.Equal(demo.Value, []string{"--demo"}) || len(demo.Rules) != 1 || !demo.Rules[0].Features["is_demo_user"] {
		t.Errorf("single-value argument with rules: %+v", demo)
	}
	if res := a.Game[3]; len(res.Value) != 4 || res.Value[3] != "${resolution_height}" {
		t.Errorf("list argument: %+v", res)
	}
	if osx := a.JVM[0]; osx.Rules[0].OS == nil || osx.Rules[0].OS.Name != "osx" {
		t.Errorf("os rule: %+v", osx)
	}
	if x86 := a.JVM[1]; x86.Rules[0].OS.Arch != "x86" || !slices.Equal(x86.Value, []string{"-Xss1M"}) {
		t.Errorf("arch rule: %+v", x86)
	}
}

func TestArgumentRejectsGarbage(t *testing.T) {
	var a Argument
	if err := json.Unmarshal([]byte(`{"value": 42}`), &a); err == nil {
		t.Error("a numeric value was accepted")
	}
}

func TestArgumentJSONRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		{"plain", `"--username"`, `"--username"`},
		{"single without rules", `{"rules":[],"value":["--username"]}`, `"--username"`},
		{"list without rules", `{"value":["--width","854"]}`, `{"value":["--width","854"]}`},
		{"rules", `{"rules":[{"action":"allow"}],"value":["--demo"]}`, `{"rules":[{"action":"allow"}],"value":"--demo"}`},
		{"compatibility rules", `{"compatibilityRules":[{"action":"disallow"}],"value":"--demo"}`, `{"compatibilityRules":[{"action":"disallow"}],"value":"--demo"}`},
		{"both rules", `{"rules":[{"action":"allow"}],"compatibilityRules":[{"action":"disallow"}],"value":["--width","854"]}`, `{"rules":[{"action":"allow"}],"compatibilityRules":[{"action":"disallow"}],"value":["--width","854"]}`},
		{"empty values", `{"value":[]}`, `{"value":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var original Argument
			if err := json.Unmarshal([]byte(tc.input), &original); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(original)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.want {
				t.Errorf("MarshalJSON = %s, want %s", data, tc.want)
			}
			var again Argument
			if err := json.Unmarshal(data, &again); err != nil {
				t.Fatal(err)
			}
			if len(original.Rules) == 0 {
				original.Rules = nil
			}
			if len(original.CompatibilityRules) == 0 {
				original.CompatibilityRules = nil
			}
			if !reflect.DeepEqual(again, original) {
				t.Errorf("round trip = %+v, want %+v", again, original)
			}
		})
	}
}
