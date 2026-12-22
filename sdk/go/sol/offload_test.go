package sol

import (
	"encoding/json"
	"testing"
)

func TestActionWithinAFolder(t *testing.T) {
	spec := ActionSpec{Name: "files.offload", Effect: EffectWrite, Within: "paths"}
	app := func(fs ...FolderAccess) *Manifest { return &Manifest{ID: "player", Folders: fs} }
	music := app(FolderAccess{"Music", ModeWrite})
	for _, c := range []struct {
		m    *Manifest
		args string
		want bool
	}{
		{music, `{"paths":["Music/a.mp3","Music/x/y"]}`, true},
		{music, `{"paths":["Music"]}`, true},
		{music, `{"paths":"Music/a.mp3"}`, true},
		{app(FolderAccess{"*", ModeWrite}), `{"paths":["Anything/a"]}`, true},
		{app(FolderAccess{"Music", ModeRead}), `{"paths":["Music/a.mp3"]}`, false},
		{app(), `{"paths":["Music/a.mp3"]}`, false},
		{nil, `{"paths":["Music/a.mp3"]}`, false},
		{music, `{"paths":["Music/a.mp3","Notes/b"]}`, false},
		{music, `{"paths":["Musical/a"]}`, false},
		{music, `{"paths":["music/a"]}`, false},
		{music, `{"paths":["Music/../Notes"]}`, false},
		{music, `{"paths":["Music/./a"]}`, false},
		{music, `{"paths":["Music//a"]}`, false},
		{music, `{"paths":["/Music/a"]}`, false},
		{music, `{"paths":["Music/a/"]}`, false},
		{music, `{"paths":["Music\\..\\Notes"]}`, false},
		{music, `{"paths":[""]}`, false},
		{music, `{"paths":[]}`, false},
		{music, `{"paths":null}`, false},
		{music, `{"paths":[1]}`, false},
		{music, `{"paths":{"a":"Music/a"}}`, false},
		{music, `{}`, false},
		{music, ``, false},
		{music, `[]`, false},
		{music, `{"paths":["Music/a"]} {"paths":["Notes"]}`, false},
		// What another JSON reader could take for the same property.
		{music, `{"paths":["Music/a"],"paths":["Notes"]}`, false},
		{music, `{"paths":["Notes"],"paths":["Music/a"]}`, false},
		{music, `{"paths":["Music/a"],"Paths":["Notes"]}`, false},
		{music, `{"PATHS":["Notes"],"paths":["Music/a"]}`, false},
		{music, `{"path\u017f":["Notes"],"paths":["Music/a"]}`, false},
		{music, `{"x":{"paths":["Notes"]},"paths":["Music/a"]}`, true},
	} {
		if got := spec.Covers(c.m, json.RawMessage(c.args)); got != c.want {
			t.Errorf("%s: %v, want %v", c.args, got, c.want)
		}
	}
	spec.Effect = EffectDestructive
	if spec.Covers(music, json.RawMessage(`{"paths":["Music/a.mp3"]}`)) {
		t.Error("a destructive action is never covered")
	}
	spec.Effect, spec.Within = EffectWrite, ""
	if spec.Covers(music, json.RawMessage(`{"paths":["Music/a.mp3"]}`)) {
		t.Error("covered without within")
	}
	for name, action := range map[string]string{
		"no such property": `{"name":"files.x","effect":"write","within":"paths","input":{"type":"object","properties":{"path":{"type":"string"}}}}`,
		"no input":         `{"name":"files.x","effect":"write","within":"paths"}`,
		"destructive":      `{"name":"files.x","effect":"destructive","within":"paths","input":{"type":"object","properties":{"paths":{"type":"array"}}}}`,
	} {
		if _, err := ParseManifest([]byte(`{"id":"files","version":"1","exec":"files","actions":[` + action + `]}`)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
