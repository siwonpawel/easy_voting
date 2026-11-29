package eurovision

import (
	"reflect"
	"testing"
)

func TestExtractVideoIDsURLForms(t *testing.T) {
	const id = "abcdEFGH123"
	forms := []string{
		id,
		"youtube.com/watch?v=" + id,
		"https://www.youtube.com/watch?v=" + id,
		"http://m.youtube.com/watch?v=" + id + "&t=30s",
		"https://music.youtube.com/watch?v=" + id + "&list=PLxyz",
		"https://youtu.be/" + id + "?t=42",
		"youtu.be/" + id,
		"https://www.youtube.com/shorts/" + id,
		"https://www.youtube.com/embed/" + id,
		"https://www.youtube.com/live/" + id,
		"https://www.youtube-nocookie.com/embed/" + id,
		"www.youtube.com/watch?v=" + id + "&feature=share",
		"?v=" + id,
		"&v=" + id,
		"<https://youtu.be/" + id + ">,",
		"(https://youtu.be/" + id + ").",
	}
	for _, form := range forms {
		got := ExtractVideoIDs(form)
		if len(got.IDs) != 1 || got.IDs[0] != id {
			t.Errorf("form %q: got %+v, want [%s]", form, got, id)
		}
		if len(got.Invalid) != 0 {
			t.Errorf("form %q: unexpected invalid entries %+v", form, got.Invalid)
		}
	}
}

func TestExtractVideoIDsDedupOrder(t *testing.T) {
	// First occurrence wins; order of first occurrences is preserved.
	in := "zyxwVUTS987 abcdEFGH123 https://youtu.be/zyxwVUTS987 abcdEFGH123 QQQ-wwwWW11"
	got := ExtractVideoIDs(in)
	want := []string{"zyxwVUTS987", "abcdEFGH123", "QQQ-wwwWW11"}
	if !reflect.DeepEqual(got.IDs, want) {
		t.Errorf("ids = %v, want %v", got.IDs, want)
	}
	if !reflect.DeepEqual(got.Duplicates, []string{"zyxwVUTS987", "abcdEFGH123"}) {
		t.Errorf("duplicates = %v", got.Duplicates)
	}
}

func TestExtractVideoIDsCommaSplitting(t *testing.T) {
	// Bare comma-joined IDs split; a URL with a comma in its query stays
	// intact (extracts its ?v= id instead of splitting into garbage).
	const urlWithList = "https://www.youtube.com/watch?v=QQQ-wwwWW11&list=PL1,PL2"
	got := ExtractVideoIDs("zyxwVUTS987,abcdEFGH123 " + urlWithList)
	want := []string{"zyxwVUTS987", "abcdEFGH123", "QQQ-wwwWW11"}
	if !reflect.DeepEqual(got.IDs, want) {
		t.Errorf("ids = %v, want %v (duplicates %v, invalid %v)", got.IDs, want, got.Duplicates, got.Invalid)
	}
	if len(got.Invalid) != 0 {
		t.Errorf("invalid = %v, want none", got.Invalid)
	}
}

func TestExtractVideoIDsInvalidEntries(t *testing.T) {
	got := ExtractVideoIDs("not-a-link\nhttps://vimeo.com/12345\nshortid")
	if len(got.IDs) != 0 {
		t.Errorf("ids = %v, want none", got.IDs)
	}
	if !reflect.DeepEqual(got.Invalid, []string{"not-a-link", "https://vimeo.com/12345", "shortid"}) {
		t.Errorf("invalid = %v", got.Invalid)
	}
}

func TestExtractVideoIDsTextarea(t *testing.T) {
	// The dashboard form is a textarea: one or more entries per line.
	in := "Ćwierćfinał 1:\nhttps://www.youtube.com/watch?v=abcdEFGH123\nhttps://youtu.be/zyxwVUTS987 https://www.youtube.com/shorts/QQQ-wwwWW11\n"
	got := ExtractVideoIDs(in)
	want := []string{"abcdEFGH123", "zyxwVUTS987", "QQQ-wwwWW11"}
	if !reflect.DeepEqual(got.IDs, want) {
		t.Errorf("ids = %v, want %v", got.IDs, want)
	}
}

func TestVotingKeyFromIDs(t *testing.T) {
	if got := VotingKeyFromIDs([]string{"zyxwVUTS987", "abcdEFGH123", "QQQ-wwwWW11"}); got != "QQQ-wwwWW11,abcdEFGH123,zyxwVUTS987" {
		t.Errorf("key = %q", got)
	}
	// Lexicographic byte order, matching the JS sort and ValidateVotingKey.
	if got := VotingKeyFromIDs([]string{"AbcdEFG1234", "abcdEFGH123"}); got != "AbcdEFG1234,abcdEFGH123" {
		t.Errorf("key = %q", got)
	}
	// The input slice must not be mutated.
	in := []string{"b", "a"}
	VotingKeyFromIDs(in)
	if in[0] != "b" || in[1] != "a" {
		t.Errorf("input mutated: %v", in)
	}
}
