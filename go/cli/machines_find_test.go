package cli

import "testing"

// findMachine takes an exact ID before a slug, which can be another machine's ID.
func TestFindMachineIDFirst(t *testing.T) {
	const id = "01a24ead-0000-7000-8000-000000000001"
	all := []machineOut{{}, {}}
	all[0].ID, all[0].Slug = "01a24ead-0000-7000-8000-000000000002", id
	all[1].ID, all[1].Slug = id, "mini"
	if m, err := findMachine(all, id); err != nil || m.Slug != "mini" {
		t.Errorf("found %+v, %v; want the machine with that ID", m, err)
	}
}
