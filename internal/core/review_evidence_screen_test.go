package core_test

import (
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// poisonCase poisons one free-text field of the input with a fake token. field is "Type.Field", the Go
// names of the struct that goes into the input. heldBack means the learning put to the review is itself
// held back; otherwise build returns the id of the learning put to the review, with its evidence poisoned.
type poisonCase struct {
	field    string
	heldBack bool
	build    func(t *testing.T, s *core.Local, st *store.Store, tok string) int64
}

// exemptFields are the plain string fields of the input that are not free text: ids and codes. Each is
// "Type.Field". A field of the input that can hold text, anywhere under ReviewInput, must be in
// poisonCases or here, or be of an exempt enum type, so that a field added later cannot reach the model
// unscreened unnoticed (TestReviewInputTextFieldsAreScreenedOrExempt).
var exemptFields = []string{
	"ReviewLearning.TaskID",
	"ReviewDirective.Code",
	"ReviewCloseRecord.TaskID",
}

// exemptEnums are the named string types whose values the server checks against a fixed list when it
// writes them, so a field of one of these types is not free text. A named string type not listed here is
// treated as text.
var exemptEnums = []string{
	"LearningKind", "LearningStatus", "DirectiveScope", "CriterionResult", "TaskStatus", "LessonKind", "Impact",
}

// closeCase builds a poisonCase for a field of the close record: the source task closes with a clean
// record, then mod poisons one field of the request.
func closeCase(field string, mod func(r *core.TaskCloseRequest, tok string)) poisonCase {
	return poisonCase{field: field, build: func(t *testing.T, s *core.Local, _ *store.Store, tok string) int64 {
		return closedTarget(t, s, "it works", func(id string, r *core.TaskCloseRequest) {
			r.ID = id
			mod(r, tok)
		})
	}}
}

// closedTarget starts a task with one criterion, closes it with a clean record that mod may change, and
// returns the id of a proposed learning whose source task it is.
func closedTarget(t *testing.T, s *core.Local, criterion string, mod func(id string, r *core.TaskCloseRequest)) int64 {
	t.Helper()
	ctx := mainCtx()
	res := must(s.TaskStart(ctx, core.TaskStartRequest{Title: "t", Goal: "g", Criteria: []string{criterion}}))(t)
	req := core.TaskCloseRequest{
		Outcome: core.TaskDone, Summary: "a summary",
		Criteria: []core.CriterionOutcome{{Ord: 1, Result: core.CriterionMet, Evidence: "ok"}},
		Lessons:  []core.Lesson{{Kind: core.LessonReuse, Text: "a clean lesson"}},
		Mistakes: []core.Mistake{{Agent: "main", Mistake: "a clean mistake", Impact: core.ImpactLow}},
	}
	mod(res.ID, &req)
	must(s.TaskClose(ctx, req))(t)
	return addLearning(t, s, ctx, "retry with exponential back-off", "b", res.ID).ID
}

// directiveCase builds a poisonCase for a field of a directive in force: the learning is clean, and one
// directive has mod applied to a clean ratify request.
func directiveCase(field string, mod func(r *core.DirectiveRatifyRequest, tok string)) poisonCase {
	return poisonCase{field: field, build: func(t *testing.T, s *core.Local, _ *store.Store, tok string) int64 {
		id := addLearning(t, s, mainCtx(), "retry with exponential back-off", "b", "").ID
		req := core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "a rule", Rule: "r"}
		mod(&req, tok)
		must(s.DirectiveRatify(opCtx(), req))(t)
		return id
	}}
}

// similarCase builds a poisonCase for a field of a similar learning: an accepted learning that the
// search finds, with mod applied to a clean add request, and note as the operator's decision note.
func similarCase(field string, mod func(r *core.LearningAddRequest, tok string), note func(tok string) string) poisonCase {
	return poisonCase{field: field, build: func(t *testing.T, s *core.Local, _ *store.Store, tok string) int64 {
		ctx := mainCtx()
		id := addLearning(t, s, ctx, "retry with exponential back-off", "b", "").ID
		req := core.LearningAddRequest{Kind: core.LearningFinding, Title: "exponential back-off for retries", Body: "b"}
		mod(&req, tok)
		sim := must(s.LearningAdd(ctx, req))(t)
		decide(t, s, sim.ID, core.LearningAccepted, note(tok))
		return id
	}}
}

// ownCase builds a poisonCase for a field of the learning itself, which holds the learning back.
func ownCase(field string, mod func(r *core.LearningAddRequest, tok string)) poisonCase {
	return poisonCase{field: field, heldBack: true, build: func(t *testing.T, s *core.Local, _ *store.Store, tok string) int64 {
		req := core.LearningAddRequest{Kind: core.LearningFinding, Title: "retry with exponential back-off", Body: "b"}
		mod(&req, tok)
		return must(s.LearningAdd(mainCtx(), req))(t).ID
	}}
}

// noNote is the decision note of a similar learning that carries none.
func noNote(string) string { return "" }

// poisonCases is one case for each free-text field of each struct that goes into the input.
func poisonCases() []poisonCase {
	return []poisonCase{
		ownCase("ReviewLearning.Title", func(r *core.LearningAddRequest, tok string) { r.Title += " " + tok }),
		ownCase("ReviewLearning.Body", func(r *core.LearningAddRequest, tok string) { r.Body = tok }),
		ownCase("ReviewLearning.Target", func(r *core.LearningAddRequest, tok string) { r.Target = tok }),
		ownCase("ReviewLearning.Rationale", func(r *core.LearningAddRequest, tok string) { r.Rationale = tok }),
		ownCase("ReviewLearning.Example", func(r *core.LearningAddRequest, tok string) { r.Example = tok }),
		// The category is checked to a plain form when it is written, which no token fits, so the row is
		// written straight through the store. SplitHeldBack does not read it; the input screens it.
		{field: "ReviewLearning.Category", build: func(t *testing.T, s *core.Local, st *store.Store, tok string) int64 {
			addLearning(t, s, mainCtx(), "a first learning, so the project exists", "b", "")
			var id int64
			err := st.WithTx(context.Background(), func(q store.Querier) error {
				var err error
				id, err = store.InsertLearning(context.Background(), q, store.LearningRow{
					Project: projA, Agent: "main", Kind: "finding", Title: "retry with exponential back-off", Body: "b",
					Status: "proposed", CreatedAt: time.Now().UTC(), Category: tok,
				})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return id
		}},

		directiveCase("ReviewDirective.Agent", func(r *core.DirectiveRatifyRequest, tok string) {
			r.Scope, r.Agent = core.ScopeAgent, tok
		}),
		directiveCase("ReviewDirective.Title", func(r *core.DirectiveRatifyRequest, tok string) { r.Title = tok }),
		directiveCase("ReviewDirective.AppliesWhen", func(r *core.DirectiveRatifyRequest, tok string) { r.AppliesWhen = tok }),
		directiveCase("ReviewDirective.Rule", func(r *core.DirectiveRatifyRequest, tok string) { r.Rule = tok }),
		directiveCase("ReviewDirective.Rationale", func(r *core.DirectiveRatifyRequest, tok string) { r.Rationale = tok }),
		directiveCase("ReviewDirective.ReviewerCheck", func(r *core.DirectiveRatifyRequest, tok string) { r.ReviewerCheck = tok }),
		directiveCase("ReviewDirective.Example", func(r *core.DirectiveRatifyRequest, tok string) { r.Example = tok }),

		similarCase("ReviewSimilar.Title", func(r *core.LearningAddRequest, tok string) { r.Title += " " + tok }, noNote),
		similarCase("ReviewSimilar.Body", func(r *core.LearningAddRequest, tok string) { r.Body = tok }, noNote),
		similarCase("ReviewSimilar.Target", func(r *core.LearningAddRequest, tok string) { r.Target = tok }, noNote),
		similarCase("ReviewSimilar.Rationale", func(r *core.LearningAddRequest, tok string) { r.Rationale = tok }, noNote),
		similarCase("ReviewSimilar.Example", func(r *core.LearningAddRequest, tok string) { r.Example = tok }, noNote),
		similarCase("ReviewSimilar.DecisionNote", func(*core.LearningAddRequest, string) {}, func(tok string) string { return tok }),

		closeCase("ReviewCloseRecord.Summary", func(r *core.TaskCloseRequest, tok string) { r.Summary = tok }),
		closeCase("ReviewCloseRecord.NoLessonsReason", func(r *core.TaskCloseRequest, tok string) { r.NoLessonsReason = tok }),
		closeCase("ReviewCriterion.Evidence", func(r *core.TaskCloseRequest, tok string) { r.Criteria[0].Evidence = tok }),
		{field: "ReviewCriterion.Criterion", build: func(t *testing.T, s *core.Local, _ *store.Store, tok string) int64 {
			return closedTarget(t, s, "it works "+tok, func(id string, r *core.TaskCloseRequest) { r.ID = id })
		}},
		closeCase("Lesson.Text", func(r *core.TaskCloseRequest, tok string) {
			r.Lessons = append(r.Lessons, core.Lesson{Kind: core.LessonReuse, Text: tok})
		}),
		closeCase("Lesson.Why", func(r *core.TaskCloseRequest, tok string) {
			r.Lessons = append(r.Lessons, core.Lesson{Kind: core.LessonReuse, Text: "t", Why: tok})
		}),
		closeCase("Lesson.Correction", func(r *core.TaskCloseRequest, tok string) {
			r.Lessons = append(r.Lessons, core.Lesson{Kind: core.LessonReuse, Text: "t", Correction: tok})
		}),
		closeCase("Mistake.Agent", func(r *core.TaskCloseRequest, tok string) {
			r.Mistakes = append(r.Mistakes, core.Mistake{Agent: tok, Mistake: "m", Impact: core.ImpactLow})
		}),
		closeCase("Mistake.Mistake", func(r *core.TaskCloseRequest, tok string) {
			r.Mistakes = append(r.Mistakes, core.Mistake{Agent: "main", Mistake: tok, Impact: core.ImpactLow})
		}),
		closeCase("Mistake.Correction", func(r *core.TaskCloseRequest, tok string) {
			r.Mistakes = append(r.Mistakes, core.Mistake{Agent: "main", Mistake: "m", Impact: core.ImpactLow, Correction: tok})
		}),
		closeCase("Mistake.Prevention", func(r *core.TaskCloseRequest, tok string) {
			r.Mistakes = append(r.Mistakes, core.Mistake{Agent: "main", Mistake: "m", Impact: core.ImpactLow, Prevention: tok})
		}),
	}
}

// TestReviewInputsScreensEachFreeTextField poisons one field at a time, in a world of its own, and checks
// that the token is nowhere in the input, that the piece left out is counted once, and that a learning
// whose own text matches is held back and gets no input.
func TestReviewInputsScreensEachFreeTextField(t *testing.T) {
	tok := fakeToken("d")
	for _, c := range poisonCases() {
		t.Run(c.field, func(t *testing.T) {
			s, st := openLocal(t)
			id := c.build(t, s, st, tok)
			got := must(s.ReviewInputs(context.Background(), projA))(t)
			b, err := json.Marshal(got.Inputs)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), tok[:12]) {
				t.Fatalf("the token is in the input: %s", b)
			}
			if c.heldBack {
				if !slices.Equal(got.HeldBack, []int64{id}) || len(got.Inputs) != 0 {
					t.Errorf("held back = %v, inputs = %d; want learning %d held back and no input", got.HeldBack, len(got.Inputs), id)
				}
				return
			}
			if in := inputFor(t, got, id); in.Omitted != 1 {
				t.Errorf("omitted = %d, want 1 for the one poisoned field", in.Omitted)
			}
		})
	}
}

// inputFields is what walkInputType found under a type: every field it visited ("Type.Field"), the
// fields that hold text, the named string types it met, and the fields it cannot check. A type of the
// package of the root type is named bare in a key; a type of any other package is named by its package
// path and name, and an anonymous struct by the field that holds it (see typeKey).
type inputFields struct {
	all, text, unchecked map[string]bool
	namedStrings         map[string]bool
	home                 string // import path of the package of the root type
}

// newInputFields returns an empty inputFields for a walk from root.
func newInputFields(root reflect.Type) *inputFields {
	return &inputFields{
		all: map[string]bool{}, text: map[string]bool{}, unchecked: map[string]bool{}, namedStrings: map[string]bool{},
		home: root.PkgPath(),
	}
}

// typeKey names a struct type in a field key so that two distinct types never share a name. A named type
// of the root's package is its bare name (the form the poison cases and exemptions use); a named type
// from another package is its package path and name, so a same-named type there stays apart; an anonymous
// struct has no name, so it is named by via, the key of the field that holds it, plus "{}".
func (f *inputFields) typeKey(typ reflect.Type, via string) string {
	switch {
	case typ.Name() == "":
		return via + "{}"
	case typ.PkgPath() == f.home:
		return typ.Name()
	default:
		return typ.PkgPath() + "." + typ.Name()
	}
}

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

// writesItself reports whether encoding/json asks t, or a pointer to t, to write its own JSON: it
// implements json.Marshaler (json.RawMessage does) or encoding.TextMarshaler. What such a type writes
// cannot be known from its fields, so the walk treats it as text.
func writesItself(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return t.Implements(jsonMarshalerType) || p.Implements(jsonMarshalerType) ||
		t.Implements(textMarshalerType) || p.Implements(textMarshalerType)
}

// isByteSlice reports whether t is a slice of bytes, which encoding/json writes as a base64 string.
func isByteSlice(t reflect.Type) bool {
	return t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8
}

// walkInputType walks typ and every type reachable from it through struct fields, slices, arrays,
// pointers and maps, and records each field in f. A field holds text when its type, once the pointer,
// slice, array or map around it is peeled off, is a string kind, or when any layer of it (as peeled) is a
// byte slice, or a type that writes its own JSON (json.Marshaler or encoding.TextMarshaler, json.RawMessage
// and time.Time among them): a map counts both its key and its value. A field tagged `json:"-"` is not in
// the JSON the model gets, so the walk does not go into it, and a named unexported field is not marshalled.
// An embedded struct is different: encoding/json promotes its exported fields into the parent whether or
// not the embedded type is exported, so the walk goes into it, unless the field carries a JSON name, which
// makes it an ordinary named field. A field of interface type is recorded as unchecked, because its content
// cannot be known from the type. Fields are named by the type's key (see typeKey) and the field name, so
// two types with a field of the same name stay apart even when the types share a name, whether they come
// from different packages or are anonymous structs. via is the key of the field that led to typ, "" for
// the root; it names an anonymous struct. A type is walked once, so an identical type held by two fields
// is keyed by the first.
func walkInputType(typ reflect.Type, f *inputFields, seen map[reflect.Type]bool, via string) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
		typ = typ.Elem()
	}
	if typ.Kind() == reflect.Map {
		walkInputType(typ.Key(), f, seen, via+"[key]")
		walkInputType(typ.Elem(), f, seen, via)
		return
	}
	if typ.Kind() != reflect.Struct || seen[typ] || writesItself(typ) {
		return
	}
	seen[typ] = true
	tk := f.typeKey(typ, via)
	for i := 0; i < typ.NumField(); i++ {
		fld := typ.Field(i)
		key := tk + "." + fld.Name
		f.all[key] = true
		tag, _, _ := strings.Cut(fld.Tag.Get("json"), ",")
		if fld.Tag.Get("json") == "-" { // exactly "-": "-," would name the field "-"
			continue
		}
		base := fld.Type
		for base.Kind() == reflect.Pointer {
			base = base.Elem()
		}
		embeddedStruct := fld.Anonymous && base.Kind() == reflect.Struct
		if embeddedStruct && tag == "" && !writesItself(base) {
			// Promoted: its fields are named under the embedded type's own name.
			walkInputType(base, f, seen, key)
			continue
		}
		// encoding/json marshals an unexported field only when it is an embedded struct; with a JSON name
		// that is an ordinary named field, and one that writes itself is handled as a leaf below.
		if !fld.IsExported() && !embeddedStruct {
			continue
		}
		leaf := fld.Type
	peel:
		for {
			if writesItself(leaf) || isByteSlice(leaf) {
				f.text[key] = true
				break
			}
			switch leaf.Kind() {
			case reflect.Pointer, reflect.Slice, reflect.Array:
				leaf = leaf.Elem()
			case reflect.Map:
				// A map holds text when its key or its value does. Walk both, and take the value as the leaf.
				if k := leaf.Key(); k.Kind() == reflect.String || writesItself(k) {
					if writesItself(k) {
						f.text[key] = true
					} else {
						f.noteText(key, k)
					}
				}
				walkInputType(leaf.Key(), f, seen, key+"[key]")
				leaf = leaf.Elem()
			default:
				switch {
				case leaf.Kind() == reflect.Interface:
					f.unchecked[key] = true
				case leaf.Kind() == reflect.String:
					f.noteText(key, leaf)
				case leaf.Kind() == reflect.Struct:
					walkInputType(leaf, f, seen, key)
				}
				break peel
			}
		}
	}
}

// noteText records that field key holds text of type t. A named string type is noted by name, so that
// the test can tell an enum from text; a field of an exempt enum is not text.
func (f *inputFields) noteText(key string, t reflect.Type) {
	if t.Name() != "string" {
		f.namedStrings[t.Name()] = true
		if slices.Contains(exemptEnums, t.Name()) {
			return
		}
	}
	f.text[key] = true
}

// TestReviewInputTextFieldsAreScreenedOrExempt guards the screen against a field added anywhere in the
// input. It walks ReviewInput by reflection, through struct, slice, array, pointer and map fields, and
// into embedded structs whether or not their type is exported, and requires every field that can hold
// text to have a poison case or to be listed exempt. A field can hold text when it is a string, a []string,
// a *string, a map with string keys or values, a named string type that is not a listed enum, a byte
// slice (json.RawMessage included), or a type that writes its own JSON (json.Marshaler or
// encoding.TextMarshaler, time.Time among them). It also fails on an interface field, whose content
// cannot be checked, and on a name in the poison cases or the exempt lists that matches no field, a typo
// or a stale entry. It fails if the walk finds no text field, or does not find every poison case, every
// exempt field and a set of fields known to be screened, so a broken detector cannot pass by finding
// nothing to check.
//
// It does not check that a poison case really reaches its field, which the case itself does, and it
// reads the types, not the values: text built from a field of another kind (an int formatted into a
// string, say) is out of its reach.
func TestReviewInputTextFieldsAreScreenedOrExempt(t *testing.T) {
	root := reflect.TypeOf(core.ReviewInput{})
	f := newInputFields(root)
	walkInputType(root, f, map[reflect.Type]bool{}, "")

	// The detector must have found text, or every check below that loops over f.text passes vacuously.
	if len(f.text) == 0 {
		t.Fatal("the walk found no field that holds text; the detector is broken")
	}
	for _, key := range []string{"ReviewLearning.Title", "ReviewDirective.Rule", "ReviewSimilar.DecisionNote", "ReviewCriterion.Evidence", "Lesson.Text", "Mistake.Prevention"} {
		if !f.text[key] {
			t.Errorf("the walk did not find %s as a field that holds text; the detector is broken", key)
		}
	}

	covered := map[string]bool{}
	for _, c := range poisonCases() {
		covered[c.field] = true
		if !f.all[c.field] {
			t.Errorf("poison case %q matches no field of the input", c.field)
		} else if !f.text[c.field] {
			t.Errorf("poison case %q is a field the walk does not take as text", c.field)
		}
	}
	for _, name := range exemptFields {
		covered[name] = true
		if !f.all[name] {
			t.Errorf("exempt field %q matches no field of the input", name)
		} else if !f.text[name] {
			t.Errorf("exempt field %q is a field the walk does not take as text, so the exemption is stale", name)
		}
	}
	for _, name := range exemptEnums {
		if !f.namedStrings[name] {
			t.Errorf("exempt enum %q matches no named string type of the input", name)
		}
	}
	for key := range f.text {
		if !covered[key] {
			t.Errorf("%s holds text that goes to the model, with no poison case and not listed as exempt", key)
		}
	}
	for key := range f.unchecked {
		t.Errorf("%s is an interface: what it holds cannot be checked, so it cannot be part of the input", key)
	}
	// The walk must have reached the nested types, or a broken walk would pass with nothing to check.
	for _, key := range []string{"ReviewInput.Learning", "ReviewLearning.Title", "ReviewDirective.Rule", "ReviewSimilar.DecisionNote", "ReviewCriterion.Evidence", "Lesson.Text", "Mistake.Prevention"} {
		if !f.all[key] {
			t.Errorf("the walk did not reach %s", key)
		}
	}
}

// textMarshaled and jsonMarshaled are types that write their own text or JSON, for the walker test.
type textMarshaled struct{ n int }

func (textMarshaled) MarshalText() ([]byte, error) { return []byte("x"), nil }

type jsonMarshaled struct{ n int }

func (jsonMarshaled) MarshalJSON() ([]byte, error) { return []byte(`"x"`), nil }

// hiddenEmbedded is an unexported type whose exported fields JSON promotes when it is embedded.
type hiddenEmbedded struct{ Promoted string }

// namedEmbedded is embedded with a JSON name, so it is an ordinary named field and not promoted.
type namedEmbedded struct{ Inner string }

// freeText is a named string type that is not a listed enum, so the walker must take it as text.
type freeText string

// Lesson has the name of core.Lesson and a Text field like it, but it is a type of another package
// (this test package), so the walker must keep its fields apart from core.Lesson's.
type Lesson struct{ Text string }

// walkSample holds one field of each kind the walker must take as text or follow, and several it must not.
type walkSample struct {
	hiddenEmbedded
	*namedEmbedded `json:"named"`
	Bytes          []byte
	Raw            json.RawMessage
	Time           time.Time
	Text           textMarshaled
	JSON           *jsonMarshaled
	List           []jsonMarshaled
	KeyText        map[string]int // text in the key only
	ValueText      map[int]string // text in the value only
	Named          freeText
	Open           any // an interface: its content cannot be checked
	Count          int
	Counts         map[int]int
	Skipped        string `json:"-"`
	hidden         string
	// Two types that share a name, from different packages.
	Mine   Lesson
	Theirs core.Lesson
	// Two anonymous structs that share a field name and differ in type.
	Anon1 struct{ Note string }
	Anon2 struct {
		Note  string
		Extra int
	}
}

// TestWalkInputTypeFindsEveryKindOfText proves the walker on a type of its own, so the guard does not
// rest on the real input happening to hold such a field: it must take each of the kinds above as text
// (a map by its key or its value, a named string type that is not an enum), report an interface as
// unchecked, go into an unexported embedded struct, and leave out an int, an int map, a field tagged "-"
// and an unexported field.
func TestWalkInputTypeFindsEveryKindOfText(t *testing.T) {
	root := reflect.TypeOf(walkSample{})
	f := newInputFields(root)
	walkInputType(root, f, map[reflect.Type]bool{}, "")
	for _, key := range []string{
		"hiddenEmbedded.Promoted", "walkSample.Bytes", "walkSample.Raw", "walkSample.Time", "walkSample.Text", "walkSample.JSON",
		"walkSample.List", "namedEmbedded.Inner", "walkSample.KeyText", "walkSample.ValueText", "walkSample.Named",
	} {
		if !f.text[key] {
			t.Errorf("%s was not taken as text; text = %v", key, f.text)
		}
	}
	// namedEmbedded has a JSON name and is reached as an ordinary field of *namedEmbedded, which is a struct.
	for _, key := range []string{"walkSample.Count", "walkSample.Counts", "walkSample.Skipped", "walkSample.hidden", "walkSample.Open"} {
		if f.text[key] {
			t.Errorf("%s was taken as text, but it is not marshalled as text", key)
		}
	}
	if !f.namedStrings["freeText"] {
		t.Errorf("the named string type freeText was not met; namedStrings = %v", f.namedStrings)
	}
	if len(f.unchecked) != 1 || !f.unchecked["walkSample.Open"] {
		t.Errorf("unchecked = %v, want only walkSample.Open, the interface", f.unchecked)
	}
}

// TestWalkInputTypeKeepsSameNamedTypesApart proves that two types that share a name never share a key: a
// type of this package and core.Lesson (the names are the same, the packages differ), and two anonymous
// structs with a field of the same name.
func TestWalkInputTypeKeepsSameNamedTypesApart(t *testing.T) {
	root := reflect.TypeOf(walkSample{})
	f := newInputFields(root)
	walkInputType(root, f, map[reflect.Type]bool{}, "")
	for _, key := range []string{
		"Lesson.Text", // this package's, named bare because it is the root's package
		reflect.TypeOf(core.Lesson{}).PkgPath() + ".Lesson.Text",
		"walkSample.Anon1{}.Note",
		"walkSample.Anon2{}.Note",
	} {
		if !f.all[key] || !f.text[key] {
			t.Errorf("%s is missing from the walk, so it shares a key with another field; all = %v", key, f.all)
		}
	}
}

// TestReviewInputsIncludeEveryDirectiveInForceAndNoExpiredOne checks the two directive guarantees:
// more than the 12 an agent is given are all included, and an expired directive is left out (and not
// counted as omitted, since it was not screened out).
func TestReviewInputsIncludeEveryDirectiveInForceAndNoExpiredOne(t *testing.T) {
	s, _ := openLocal(t)
	clockAt(s, t0)
	id := addLearning(t, s, mainCtx(), "retry with exponential back-off", "b", "").ID
	for i := 0; i < 14; i++ {
		must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: fmt.Sprintf("live %02d", i), Rule: "r"}))(t)
	}
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "lapsing", Rule: "r", ReviewBy: "2026-11-05"}))(t)

	in := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), id)
	if len(in.Directives) != 15 {
		t.Fatalf("before expiry: %d directives, want all 15 (more than the 12 an agent is given)", len(in.Directives))
	}

	clockAt(s, time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC))
	in = inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), id)
	if len(in.Directives) != 14 || in.Omitted != 0 {
		t.Fatalf("after expiry: %d directives, omitted %d; want the 14 in force and 0", len(in.Directives), in.Omitted)
	}
	for _, d := range in.Directives {
		if d.Title == "lapsing" {
			t.Errorf("the expired directive %s is in the input", d.Code)
		}
	}
}

// TestReviewInputHashFollowsTheCloseRecord checks that a change to the close record of the source task
// changes the hash. A closed task cannot be closed again, so the summary is changed straight through the
// store, as an edit of the data would.
func TestReviewInputHashFollowsTheCloseRecord(t *testing.T) {
	s, st := openLocal(t)
	id := closedTarget(t, s, "it works", func(id string, r *core.TaskCloseRequest) { r.ID = id })
	in := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), id)
	h1 := in.Hash

	err := st.WithTx(context.Background(), func(q store.Querier) error {
		_, err := q.ExecContext(context.Background(), `UPDATE tasks SET outcome_summary = ? WHERE id = ?`, "a changed summary", in.Close.TaskID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	after := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), id)
	if after.Close == nil || after.Close.Summary != "a changed summary" || after.Hash == h1 {
		t.Errorf("after the close record changed: summary %+v, hash equal %v; want the new summary and a new hash", after.Close, after.Hash == h1)
	}
}

// TestSimilarLearningsAreAcceptedOnlyAndListedById checks that proposed and rejected learnings that
// match better than an accepted one do not push it out of the search, and that the similar learnings are
// listed by id whatever their rank, so the hash follows the set and not its order.
func TestSimilarLearningsAreAcceptedOnlyAndListedById(t *testing.T) {
	s, _ := openLocal(t)
	ctx := mainCtx()
	target := addLearning(t, s, ctx, "retry exponential back-off policy", "b", "")
	// The worst match is the first written and the best the last, so rank order is the reverse of id order.
	weak := addLearning(t, s, ctx, "policy", "b", "")
	middle := addLearning(t, s, ctx, "retry policy", "b", "")
	best := addLearning(t, s, ctx, "retry exponential back-off policy", "b", "")
	for _, l := range []*core.Learning{weak, middle, best} {
		decide(t, s, l.ID, core.LearningAccepted, "")
	}
	// More than the 25 hits the search reads, all matching better than the accepted ones. They are
	// proposed (a rejected one is crowded out the same way), and must take no slot.
	for i := 0; i < 30; i++ {
		l := addLearning(t, s, ctx, "retry exponential back-off policy retry exponential back-off policy", "b", "")
		if i%2 == 0 {
			decide(t, s, l.ID, core.LearningRejected, "no")
		}
	}

	in := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), target.ID)
	var ids []int64
	for _, sim := range in.Similar {
		ids = append(ids, sim.ID)
	}
	if want := []int64{weak.ID, middle.ID, best.ID}; !slices.Equal(ids, want) {
		t.Errorf("similar ids = %v, want the three accepted learnings, by id: %v", ids, want)
	}
}

// TestReviewInputsReturnsAtMostOneBatchAndDoesNotStarveTheRest checks the batch cap: with more proposed
// learnings than one call takes, the newest are returned, and once those have a stored hash they are
// Unchanged and take no slot, so the next call reaches the oldest.
func TestReviewInputsReturnsAtMostOneBatchAndDoesNotStarveTheRest(t *testing.T) {
	s, st := openLocal(t)
	ctx := mainCtx()
	const total = 22 // above the batch size of 20
	var ids []int64
	for i := 0; i < total; i++ {
		ids = append(ids, addLearning(t, s, ctx, fmt.Sprintf("learning number %d", i), "b", "").ID)
	}

	first := must(s.ReviewInputs(context.Background(), projA))(t)
	if len(first.Inputs) != 20 || first.Inputs[0].Learning.ID != ids[total-1] || len(first.Unchanged) != 0 {
		t.Fatalf("first call: %d inputs, %d unchanged; want 20 inputs, newest first", len(first.Inputs), len(first.Unchanged))
	}
	for _, in := range first.Inputs {
		aiReviewSuggests(t, st, in.Learning.ID)
		if err := s.RecordReviewInput(context.Background(), projA, in.Learning.ID, in.Hash); err != nil {
			t.Fatal(err)
		}
	}

	second := must(s.ReviewInputs(context.Background(), projA))(t)
	if len(second.Unchanged) != 20 || len(second.Inputs) != 2 ||
		second.Inputs[0].Learning.ID != ids[1] || second.Inputs[1].Learning.ID != ids[0] {
		t.Errorf("second call: %d unchanged, %d inputs; want 20 unchanged and the 2 oldest", len(second.Unchanged), len(second.Inputs))
	}
}

// TestReviewInputsReturnsALearningWithNoStoredHashAgainAndSoItCanDelayOlderOnes pins the current
// behaviour that cut (d) of PLAN M6.8 item 6 has to handle. A learning whose run was refused or failed
// keeps no hash, so it takes a slot on every call: here the 20 newest are never recorded, and the two
// older learnings are not reached on the second call either.
func TestReviewInputsReturnsALearningWithNoStoredHashAgainAndSoItCanDelayOlderOnes(t *testing.T) {
	s, _ := openLocal(t)
	ctx := mainCtx()
	const total = 22 // above the batch size of 20
	var ids []int64
	for i := 0; i < total; i++ {
		ids = append(ids, addLearning(t, s, ctx, fmt.Sprintf("learning number %d", i), "b", "").ID)
	}

	first := must(s.ReviewInputs(context.Background(), projA))(t)
	second := must(s.ReviewInputs(context.Background(), projA))(t)
	if len(second.Inputs) != 20 || len(second.Unchanged) != 0 {
		t.Fatalf("second call: %d inputs, %d unchanged; want the same 20 inputs again and none unchanged", len(second.Inputs), len(second.Unchanged))
	}
	for i := range second.Inputs {
		if second.Inputs[i].Learning.ID != first.Inputs[i].Learning.ID {
			t.Errorf("input %d: learning %d, want %d, as on the first call", i, second.Inputs[i].Learning.ID, first.Inputs[i].Learning.ID)
		}
		if second.Inputs[i].Learning.ID == ids[0] || second.Inputs[i].Learning.ID == ids[1] {
			t.Errorf("the older learning %d was reached while the 20 newest have no stored hash", second.Inputs[i].Learning.ID)
		}
	}
}
