package store

import "context"

// Copied is what was with the agents in the shared database when this one was copied from it (CopyFile): the updated_at
// that each thing had then, by its ID. It's empty in a database that isn't a copy.
type Copied map[string]string

// Has reports whether the thing with this ID is still as it was copied, so that it's the shared database's agents' to do.
// Once the user changes it here, or sends it again, it's this database's.
func (c Copied) Has(id, updatedAt string) bool { at, ok := c[id]; return ok && at == updatedAt }

// Copied reads them.
func (t *Tx) Copied(ctx context.Context) (Copied, error) {
	rows, err := t.q.ListCopiedWork(ctx)
	if err != nil {
		return nil, err
	}
	out := make(Copied, len(rows))
	for _, r := range rows {
		out[r.RowID] = r.RowUpdatedAt
	}
	return out, nil
}

// ForgetCopied ends the shared database's claim on the thing with this ID, when the user sends it to the agents here.
// Sending it changes its status, not the updated_at that Has compares.
func (t *Tx) ForgetCopied(ctx context.Context, id string) error { return t.q.ForgetCopied(ctx, id) }
