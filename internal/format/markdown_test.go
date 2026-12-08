package format

import (
	"net/url"
	"strings"
	"testing"
)

func TestAssignmentMarkdown(t *testing.T) {
	page := &url.URL{Scheme: "https", Host: "canvas.example.edu", Path: "/courses/7/assignments/9"}
	source := `
	 <script>script_secret</script><style>.rule { color:red; }</style>
	 <span aria-hidden="true">decorative_secret</span><span hidden>hidden_secret</span>
	 <div style="display: none !important">styled_secret</div>
	 <h2>Instructions</h2>
	 <p>Use <a href="../../files/42">the handout</a> or <a href="#rubric">the rubric</a>.</p>
	 <a href="javascript:alert(1)">Unsafe target</a>
	 <a href="/files/77/download?verifier=signed_secret">Signed handout</a>
	 <a href="https://store.example.edu/resource?X-Amz-Signature=s3_secret">Signed storage</a>
	 <img src="/files/8.png" alt="Phase diagram"><img src="/track.png" alt="">
	 <ul><li>Setup<ul><li>Nested item</li></ul></li></ul>
	 <pre><code class="language-go">  fmt.Println("hello")

  return
</code></pre>
	 <table><thead><tr><th>Item</th><th>Points</th></tr></thead><tbody><tr><td>Code</td><td>5</td></tr></tbody></table>
	 <p>Solve <img class="equation_image" data-equation-content="x_1^2 + 1" alt="Equation">.</p>
	 <math><mfrac><mi>a</mi><mi>b</mi></mfrac></math>
	 <math><semantics><mi>y</mi><annotation encoding="application/x-tex">y_1</annotation></semantics></math>
	`
	got, err := assignmentMarkdown(source, page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Instructions", "[the handout](https://canvas.example.edu/courses/files/42)",
		"[the rubric](https://canvas.example.edu/courses/7/assignments/9#rubric)",
		"Unsafe target", "Signed handout", "Signed storage", "Phase diagram",
		"- Setup\n", "\n  - Nested item", "```go", "  fmt.Println(\"hello\")\n\n  return",
		"| Item", "| Code", "$x_1^2 + 1$", "$\\frac{a}{b}$ $y_1$",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Markdown missing %q\n%s", want, got)
		}
	}
	for _, removed := range []string{"script_secret", ".rule", "decorative_secret", "hidden_secret", "styled_secret",
		"javascript:", "signed_secret", "s3_secret", "track.png", "8.png", "<table>", "<img"} {
		if strings.Contains(got, removed) {
			t.Errorf("Markdown contains %q\n%s", removed, got)
		}
	}
}

func TestEmptyAssignmentMarkdown(t *testing.T) {
	for _, input := range []string{"", "  \n\t", "<p>&nbsp;</p><script>discarded</script>"} {
		if body, err := assignmentMarkdown(input, nil); err != nil || body != "" {
			t.Errorf("assignmentMarkdown(%q) = %q, %v", input, body, err)
		}
	}
}
