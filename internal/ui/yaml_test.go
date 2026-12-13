package ui

import (
	"strings"
	"testing"
)

const sampleYAML = `# Source: app/templates/deploy.yaml
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  labels:
    app.kubernetes.io/name: web
spec:
  replicas: 3
  paused: false
  strategy: {}
  template:
    spec:
      containers:
        - name: web
          image: "nginx:1.25"
          args:
            - --port=8080
            - -v
          env: []
          command: |
            echo "key: value"
            sleep 1
      note: null
`

func TestYAMLKeepsText(t *testing.T) {
	old := Color
	Color = true
	defer func() { Color = old }()

	out := YAML(sampleYAML)
	if Strip(out) != sampleYAML {
		t.Fatalf("text changed:\n got  %q\n want %q", Strip(out), sampleYAML)
	}
	for _, want := range []string{
		Cyan("apiVersion") + ":",             // keys
		Cyan("app.kubernetes.io/name") + ":", // keys with dots and slashes
		Yellow("3"),                          // numbers
		Magenta("false"),                     // booleans
		Magenta("null"),                      // null
		Magenta("|"),                         // block scalar indicator
		Green(`"nginx:1.25"`),                // quoted string containing a colon
		Green("--port=8080"),                 // list item strings
		Dim("{}"),                            // empty collections
		Dim("---"),                           // document separator
		Dim("# Source: app/templates/deploy.yaml"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in the colored output", want)
		}
	}
}

func TestYAMLPlainWhenColorOff(t *testing.T) {
	old := Color
	Color = false
	defer func() { Color = old }()
	if YAML(sampleYAML) != sampleYAML {
		t.Fatal("with color off the text must come back untouched")
	}
}

func TestYAMLBlockScalarContentStaysLiteral(t *testing.T) {
	old := Color
	Color = true
	defer func() { Color = old }()

	in := "data:\n  script: |\n    echo \"dough: batch ready\"\n    msg: not a key\n\n    - not a list item\n  next: 1\n"
	out := YAML(in)
	if Strip(out) != in {
		t.Fatalf("text changed: %q", Strip(out))
	}
	if strings.Contains(out, Cyan(`echo "dough`)) || strings.Contains(out, Cyan("msg")) {
		t.Fatalf("block scalar content must not be colored as keys: %q", out)
	}
	if !strings.Contains(out, Cyan("next")+": "+Yellow("1")) {
		t.Fatalf("the key after the block must be colored again: %q", out)
	}

	// a block under a list item: the next sibling key (same column as the opening key) ends the block
	in = "- command: |\n    echo hi: there\n  image: nginx\n"
	out = YAML(in)
	if Strip(out) != in || !strings.Contains(out, Cyan("image")+": "+Green("nginx")) || strings.Contains(out, Cyan("echo hi")) {
		t.Fatalf("list-item block handled wrongly: %q", out)
	}
}
