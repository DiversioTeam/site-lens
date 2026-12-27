package storage

import (
	"reflect"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestGraphOccurrencesAtomicAndLegacy(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("graph", "Graph", "")
	if err != nil {
		t.Fatal(err)
	}
	const home = "https://example.test/"
	s, err := db.CreateSite(project.ID, home, "example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(s.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	edge := func(target, text, placement string) Link {
		return Link{RunID: run.ID, SourceURL: home, TargetURL: home + target, IsInternal: true, AnchorText: text, Placement: placement}
	}
	batch := []Link{edge("guide", "Read", "navigation"), edge("help", "Help", ""), edge("guide", "Again", "navigation"), edge("guide", "Again", "navigation")}
	for _, expected := range []int{2, 0} {
		n, err := db.InsertLinks(batch)
		if err != nil || n != expected {
			t.Fatalf("edges %d: %v", n, err)
		}
	}
	read := func() map[int]string {
		rows := map[int]string{}
		ok, err := db.VisitGraphAnchors(run.ID, func(v seo.GraphAnchor, _ bool) { rows[v.Position] = v.Placement + "/" + v.Text })
		if !ok || err != nil {
			t.Fatalf("read occurrences %v %v", ok, err)
		}
		return rows
	}
	want := map[int]string{1: "navigation/Read", 2: "body/Help", 3: "navigation/Again", 4: "navigation/Again"}
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Fatalf("occurrences %+v", got)
	}
	if _, err := db.Conn().Exec("CREATE TRIGGER stop_graph BEFORE INSERT ON link_occurrences BEGIN SELECT RAISE(ABORT,'stop'); END;"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertLinks([]Link{edge("later", "push", "body")}); err == nil {
		t.Fatal("write should fail")
	}
	if got, err := db.ListLinks(run.ID); err != nil || len(got) != 2 {
		t.Fatalf("partial link retained: %+v, %v", got, err)
	}
	if _, err := db.Conn().Exec("DROP TABLE link_occurrences"); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.VisitGraphAnchors(run.ID, nil); ok || err != nil {
		t.Fatalf("legacy read %v %v", ok, err)
	}
	if _, err := db.Conn().Exec("CREATE TABLE link_occurrences(foo int)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.VisitGraphAnchors(run.ID, nil); err == nil {
		t.Fatal("malformed table silently downgraded")
	}
}
