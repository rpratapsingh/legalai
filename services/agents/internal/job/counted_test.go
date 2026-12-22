package job

import "testing"

func TestTheWorkIsReadFromTheTasksID(t *testing.T) {
	for id, want := range map[string]string{
		"task-01a2966a-6c9c-7d52-9194-2a75c10c01f8":         "task",
		"part-talk-01a2966a-6c9c-7d52-9194-2a75c10c01f8":    "part_talk",
		"table-01a2966a-6c9c-7d52-9194-2a75c10c01f8-fill-2": "table",
		"erase-due": "",
		"Task-01a2966a-6c9c-7d52-9194-2a75c10c01f8": "",
	} {
		kind, got, ok := Work(id)
		if kind != want || ok != (want != "") || ok && got.String() != "01a2966a-6c9c-7d52-9194-2a75c10c01f8" {
			t.Errorf("%s gave %q %v %v", id, kind, got, ok)
		}
	}
}
