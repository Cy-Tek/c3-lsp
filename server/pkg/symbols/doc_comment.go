package symbols

import (
	"encoding/json"
	"strings"
)

type DocCommentContract struct {
	name string
	body string
}

type DocComment struct {
	body      string
	contracts []*DocCommentContract
}

type docCommentContractJSON struct {
	Name string `json:"name"`
	Body string `json:"body"`
}

type docCommentJSON struct {
	Body      string                   `json:"body"`
	Contracts []docCommentContractJSON `json:"contracts,omitempty"`
}

// Creates a doc comment with the given body.
func NewDocComment(body string) DocComment {
	return DocComment{
		body:      body,
		contracts: []*DocCommentContract{},
	}
}

// Creates a contract with the given name and body.
// It is expected that the name begins with '@'.
func NewDocCommentContract(name string, body string) DocCommentContract {
	return DocCommentContract{
		name,
		body,
	}
}

// MarshalJSON preserves DocComment's private parsed fields for stdlib and
// dependency symbol caches.
func (d DocComment) MarshalJSON() ([]byte, error) {
	contracts := make([]docCommentContractJSON, 0, len(d.contracts))
	for _, contract := range d.contracts {
		if contract == nil {
			continue
		}
		contracts = append(contracts, docCommentContractJSON{
			Name: contract.name,
			Body: contract.body,
		})
	}

	return json.Marshal(docCommentJSON{
		Body:      d.body,
		Contracts: contracts,
	})
}

// UnmarshalJSON restores DocComment's private parsed fields from symbol caches.
func (d *DocComment) UnmarshalJSON(data []byte) error {
	var cache docCommentJSON
	if err := json.Unmarshal(data, &cache); err != nil {
		return err
	}

	d.body = cache.Body
	d.contracts = make([]*DocCommentContract, 0, len(cache.Contracts))
	for _, contract := range cache.Contracts {
		contract := NewDocCommentContract(contract.Name, contract.Body)
		d.contracts = append(d.contracts, &contract)
	}

	return nil
}

// Add contracts to the given doc comment.
func (d *DocComment) AddContracts(contracts []*DocCommentContract) {
	d.contracts = append(d.contracts, contracts...)
}

func (d *DocComment) HasContracts() bool {
	return len(d.contracts) > 0
}

func (d *DocComment) GetContracts() []*DocCommentContract {
	return d.contracts
}

func (d *DocComment) GetBody() string {
	return d.body
}

func (c *DocCommentContract) GetName() string {
	return c.name
}

func (c *DocCommentContract) GetBody() string {
	return c.body
}

// Return a string displaying the body and contracts as markdown.
func (d *DocComment) DisplayBodyWithContracts() string {
	renderer := newDocCommentMarkdownRenderer(d)
	return renderer.render()
}

type docCommentMarkdownRenderer struct {
	documentation []string
	parameters    []string
	returns       []string
	constraints   []string
	attributes    []string
	custom        []string
}

// newDocCommentMarkdownRenderer classifies a parsed C3 documentation contract
// into stable Markdown sections.
//
// The parser has already separated the free-form documentation text from
// annotation contracts. This function keeps the presentation policy isolated
// from parsing so hover, signature help, and future documentation consumers can
// share the same C3-aware rendering.
func newDocCommentMarkdownRenderer(d *DocComment) docCommentMarkdownRenderer {
	renderer := docCommentMarkdownRenderer{}
	if strings.TrimSpace(d.body) != "" {
		renderer.documentation = append(renderer.documentation, strings.TrimSpace(d.body))
	}

	for _, c := range d.contracts {
		body := strings.TrimSpace(c.body)
		switch c.name {
		case "@param":
			renderer.parameters = append(renderer.parameters, formatDocParam(body))
		case "@return", "@return?":
			renderer.returns = append(renderer.returns, formatDocReturn(body))
		case "@require":
			renderer.constraints = append(renderer.constraints, formatDocConstraint("Requires", body))
		case "@ensure":
			renderer.constraints = append(renderer.constraints, formatDocConstraint("Ensures", body))
		case "@deprecated":
			renderer.attributes = append(renderer.attributes, formatDocAttribute(c.name, body))
		case "@pure":
			renderer.attributes = append(renderer.attributes, formatDocAttribute(c.name, ""))
		default:
			renderer.custom = append(renderer.custom, formatCustomDocAnnotation(c.name, body))
		}
	}

	return renderer
}

// render emits a Markdown document with only the sections that have content.
//
// Sections follow the C3 documentation surface: free text, parameters, return
// contracts, constraints, attributes, and custom annotations. Empty sections are
// omitted so small comments remain compact in editor hover windows.
func (r docCommentMarkdownRenderer) render() string {
	sections := make([]string, 0)
	sections = appendSection(sections, "Documentation", r.documentation)
	sections = appendSection(sections, "Parameters", r.parameters)
	sections = appendSection(sections, "Returns", r.returns)
	sections = appendSection(sections, "Constraints", r.constraints)
	sections = appendSection(sections, "Attributes", r.attributes)
	sections = appendSection(sections, "Custom Annotations", r.custom)

	return strings.Join(sections, "\n\n")
}

// appendSection appends one titled Markdown section when lines are present.
func appendSection(sections []string, title string, lines []string) []string {
	if len(lines) == 0 {
		return sections
	}

	return append(sections, "### "+title+"\n\n"+strings.Join(lines, "\n"))
}

// formatDocParam renders a C3 @param contract.
//
// C3 allows an optional mutability/reference marker before the parameter name,
// followed by an optional ` : description` suffix. The marker and name are
// formatted as code so they scan cleanly in hover popups.
func formatDocParam(body string) string {
	ref := ""
	rest := body
	if strings.HasPrefix(rest, "[") {
		if close := strings.Index(rest, "]"); close >= 0 {
			ref = strings.TrimSpace(rest[:close+1])
			rest = strings.TrimSpace(rest[close+1:])
		}
	}

	name, description := splitDocDescription(rest)
	if name == "" {
		name = rest
	}

	line := "- `" + name + "`"
	if ref != "" {
		line += " `" + ref + "`"
	}
	if description != "" {
		line += " - " + description
	}

	return line
}

// formatDocReturn renders @return and @return? contracts.
//
// Fault-return annotations can contain module paths such as `io::EOF`, so the
// description splitter must not treat arbitrary colons as separators.
func formatDocReturn(body string) string {
	value, description := splitDocDescription(body)
	if value == "" {
		value = body
	}

	line := "- " + value
	if description != "" {
		value = strings.Trim(value, "`")
		line = "- `" + value + "`"
		line += " - " + description
	}

	return line
}

// formatDocConstraint renders @require and @ensure contracts.
func formatDocConstraint(kind string, body string) string {
	expression, description := splitDocDescription(body)
	if expression == "" {
		expression = body
	}

	line := "- **" + kind + ":** `" + expression + "`"
	if description != "" {
		line += " - " + description
	}

	return line
}

// formatDocAttribute renders compiler-recognized attribute-like doc contracts.
func formatDocAttribute(name string, body string) string {
	line := "- `" + name + "`"
	if body != "" {
		line += " - " + body
	}

	return line
}

// formatCustomDocAnnotation keeps unknown annotations visible without imposing
// semantics the C3 compiler itself may not assign to them.
func formatCustomDocAnnotation(name string, body string) string {
	line := "- `" + name + "`"
	if body != "" {
		line += " " + body
	}

	return line
}

// splitDocDescription separates a C3 doc-contract value from its optional
// description.
//
// The language docs describe descriptions as an optional ` : <description>`
// suffix. Requiring spaces around the colon preserves expressions and module
// paths that legitimately contain `:` or `::`.
func splitDocDescription(body string) (string, string) {
	left, right, found := strings.Cut(body, " : ")
	if !found {
		return strings.TrimSpace(body), ""
	}

	return strings.TrimSpace(left), strings.TrimSpace(right)
}

type DocCommentBuilder struct {
	docComment DocComment
}

func NewDocCommentBuilder(body string) *DocCommentBuilder {
	return &DocCommentBuilder{
		docComment: NewDocComment(body),
	}
}

func (b *DocCommentBuilder) WithContract(name string, body string) *DocCommentBuilder {
	contract := NewDocCommentContract(name, body)
	b.docComment.contracts = append(b.docComment.contracts, &contract)
	return b
}

func (b *DocCommentBuilder) Build() DocComment {
	return b.docComment
}
