package eurovision

import "testing"

func TestPointsForPosition(t *testing.T) {
	tests := []struct {
		name       string
		position   int
		totalSongs int
		want       int
	}{
		// <= 10 songs: the scale runs down to the last position, no zeros.
		{"3 songs, 1st", 1, 3, 12},
		{"3 songs, 2nd", 2, 3, 10},
		{"3 songs, 3rd", 3, 3, 8},
		{"10 songs, 1st", 1, 10, 12},
		{"10 songs, 10th", 10, 10, 1},
		// > 10 songs: positions 11+ get zero.
		{"11 songs, 1st", 1, 11, 12},
		{"11 songs, 10th", 10, 11, 1},
		{"11 songs, 11th", 11, 11, 0},
		{"12 songs, 11th", 11, 12, 0},
		{"26 songs, 26th", 26, 26, 0},
		{"full scale 12 songs", 1, 12, 12},
		// degenerate inputs
		{"position 0", 0, 5, 0},
		{"negative position", -1, 5, 0},
		{"no songs", 1, 0, 0},
		{"position beyond total", 4, 3, 0},
	}
	for _, tt := range tests {
		if got := PointsForPosition(tt.position, tt.totalSongs); got != tt.want {
			t.Errorf("%s: PointsForPosition(%d, %d) = %d, want %d",
				tt.name, tt.position, tt.totalSongs, got, tt.want)
		}
	}
}

func TestPointsScaleMatchesFrontend(t *testing.T) {
	// The exact classic Eurovision scale for the top 10 positions.
	want := []int{12, 10, 8, 7, 6, 5, 4, 3, 2, 1}
	for i, w := range want {
		if got := PointsForPosition(i+1, 25); got != w {
			t.Errorf("position %d in a 25-song voting: got %d, want %d", i+1, got, w)
		}
	}
}

func TestValidateVotingKey(t *testing.T) {
	ids, err := ValidateVotingKey("abcdEFGH123,zyxwVUTS987")
	if err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if len(ids) != 2 || ids[0] != "abcdEFGH123" || ids[1] != "zyxwVUTS987" {
		t.Errorf("unexpected id set: %v", ids)
	}

	if _, err := ValidateVotingKey("zyxwVUTS987,abcdEFGH123"); err == nil {
		t.Error("unsorted key accepted")
	}
	if _, err := ValidateVotingKey("abcdEFGH123,abcdEFGH123"); err == nil {
		t.Error("duplicate ids accepted")
	}
	if _, err := ValidateVotingKey("short,abcdEFGH123"); err == nil {
		t.Error("too-short id accepted")
	}
	if _, err := ValidateVotingKey("toolongid1234,abcdEFGH12"); err == nil {
		t.Error("too-long id accepted")
	}
	if _, err := ValidateVotingKey("bad!id!!!!!"); err == nil {
		t.Error("id with illegal characters accepted")
	}
	if _, err := ValidateVotingKey(""); err == nil {
		t.Error("empty key accepted")
	}
	if _, err := ValidateVotingKey("   "); err == nil {
		t.Error("blank key accepted")
	}
	if _, err := ValidateVotingKey("aaaaaaaaaaa,aaaaaaaaaab"); err != nil {
		t.Errorf("valid 2-id key rejected: %v", err)
	}
}
