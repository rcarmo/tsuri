package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/internal/dirlock"
)

var (
	ErrRecordMissing  = errors.New("private record missing")
	ErrRecordConflict = errors.New("private record root conflict")
)

// RecordStore is an opt-in private store, separate from legacy DirStore files.
// Empty roots represent empty trees. Objects are never changed or removed.
type RecordStore struct{ Dir string }
type RecordChange struct {
	Key    string
	Value  []byte
	Delete bool
}
type RecordCost struct{ NodesRead, NodesWritten uint64 }
type recordNode struct {
	Key   string `json:"key"`
	Value []byte `json:"value"`
	Left  string `json:"left,omitempty"`
	Right string `json:"right,omitempty"`
}
type recordTxn struct {
	store   RecordStore
	ctx     context.Context
	nodes   map[string]recordNode
	dirty   map[string][]byte
	cost    RecordCost
	checked map[string][]byte // Persisted nodes touched or emitted by this transaction.
}

const maxRecordBytes = 2 << 20

func recordDigest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func validRecordRoot(root string) bool {
	if root == "" {
		return true
	}
	b, err := hex.DecodeString(root)
	return err == nil && len(b) == 32 && strings.ToLower(root) == root
}
func recordPriority(key string) string { return recordDigest([]byte(key)) + key }
func (s RecordStore) transaction(ctx context.Context) *recordTxn {
	return &recordTxn{store: s, ctx: ctx, nodes: map[string]recordNode{}, dirty: map[string][]byte{}, checked: map[string][]byte{}}
}
func (t *recordTxn) load(root string) (recordNode, error) {
	if err := t.ctx.Err(); err != nil {
		return recordNode{}, err
	}
	if root == "" || !validRecordRoot(root) {
		return recordNode{}, fmt.Errorf("invalid private record root")
	}
	if n, ok := t.nodes[root]; ok {
		return n, nil
	}
	f, err := os.Open(filepath.Join(t.store.Dir, "records", root+".json"))
	if err != nil {
		return recordNode{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRecordBytes+1))
	if err != nil {
		return recordNode{}, err
	}
	if len(data) > maxRecordBytes || recordDigest(data) != root {
		return recordNode{}, fmt.Errorf("private record digest or size mismatch")
	}
	var n recordNode
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&n); err != nil {
		return n, err
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return n, fmt.Errorf("trailing private record data")
	}
	canonical, err := json.Marshal(n)
	if err != nil || !bytes.Equal(canonical, data) || n.Key == "" || len(n.Key) > 4096 || !validRecordRoot(n.Left) || !validRecordRoot(n.Right) {
		return n, fmt.Errorf("invalid private record node")
	}
	t.nodes[root] = n
	t.checked[root] = data
	t.cost.NodesRead++
	return n, nil
}
func (t *recordTxn) save(n recordNode) (string, error) {
	if len(n.Value) == 0 {
		n.Value = nil // Empty values have one canonical representation.
	}
	data, err := json.Marshal(n)
	if err != nil {
		return "", err
	}
	if len(data) > maxRecordBytes {
		return "", fmt.Errorf("private record too large")
	}
	root := recordDigest(data)
	t.nodes[root] = n
	t.dirty[root] = data
	return root, nil
}
func (t *recordTxn) merge(a, b string, depth int) (string, error) {
	if depth > 128 {
		return "", fmt.Errorf("private record tree too deep")
	}
	if a == "" {
		return b, nil
	}
	if b == "" {
		return a, nil
	}
	x, err := t.load(a)
	if err != nil {
		return "", err
	}
	y, err := t.load(b)
	if err != nil {
		return "", err
	}
	if recordPriority(x.Key) < recordPriority(y.Key) {
		x.Right, err = t.merge(x.Right, b, depth+1)
		if err != nil {
			return "", err
		}
		return t.save(x)
	}
	y.Left, err = t.merge(a, y.Left, depth+1)
	if err != nil {
		return "", err
	}
	return t.save(y)
}
func (t *recordTxn) change(root string, c RecordChange, depth int) (string, error) {
	if err := t.ctx.Err(); err != nil {
		return "", err
	}
	if depth > 128 {
		return "", fmt.Errorf("private record tree too deep")
	}
	if root == "" {
		if c.Delete {
			return "", nil
		}
		return t.save(recordNode{Key: c.Key, Value: c.Value})
	}
	n, err := t.load(root)
	if err != nil {
		return "", err
	}
	if c.Key == n.Key {
		if c.Delete {
			return t.merge(n.Left, n.Right, depth+1)
		}
		if bytes.Equal(n.Value, c.Value) {
			return root, nil
		}
		n.Value = c.Value
		return t.save(n)
	}
	left := c.Key < n.Key
	old := n.Right
	if left {
		old = n.Left
	}
	child, err := t.change(old, c, depth+1)
	if err != nil {
		return "", err
	}
	if child == old {
		return root, nil
	}
	if left {
		n.Left = child
	} else {
		n.Right = child
	}
	if child != "" {
		x, err := t.load(child)
		if err != nil {
			return "", err
		}
		if recordPriority(x.Key) < recordPriority(n.Key) {
			if left {
				n.Left = x.Right
				x.Right, err = t.save(n)
			} else {
				n.Right = x.Left
				x.Left, err = t.save(n)
			}
			if err != nil {
				return "", err
			}
			return t.save(x)
		}
	}
	return t.save(n)
}
func (t *recordTxn) flush(root string) error {
	data, ok := t.dirty[root]
	if !ok {
		return t.ctx.Err()
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}
	n := t.nodes[root]
	if err := t.flush(n.Left); err != nil {
		return err
	}
	if err := t.flush(n.Right); err != nil {
		return err
	}
	// Serialised immutable object installation. Existing addresses must verify.
	path := filepath.Join(t.store.Dir, "records", root+".json")
	if existing, err := os.ReadFile(path); err == nil {
		if !bytes.Equal(existing, data) {
			return fmt.Errorf("existing private object corrupt")
		}
	} else if !os.IsNotExist(err) {
		return err
	} else {
		if err = t.store.writeAtomic(path, data); err != nil {
			return err
		}
		t.cost.NodesWritten++
	}
	t.checked[root] = data
	delete(t.dirty, root)
	return nil
}
func (s RecordStore) writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".record-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return dirlock.SyncDir(filepath.Dir(path))
}

// Apply persists only changed reachable paths; it does not install a head.
func (s RecordStore) Apply(ctx context.Context, parent string, changes []RecordChange) (string, RecordCost, error) {
	t := s.transaction(ctx)
	root, err := s.apply(t, parent, changes)
	return root, t.cost, err
}

func (s RecordStore) apply(t *recordTxn, parent string, changes []RecordChange) (string, error) {
	ctx := t.ctx
	if !validRecordRoot(parent) {
		return "", fmt.Errorf("invalid parent root")
	}
	ordered := append([]RecordChange(nil), changes...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Key < ordered[j].Key })
	for i, c := range ordered {
		if c.Key == "" || !utf8.ValidString(c.Key) || len(c.Key) > 4096 || len(c.Value) > 1<<20 || (c.Delete && len(c.Value) != 0) || (i > 0 && ordered[i-1].Key == c.Key) {
			return "", fmt.Errorf("invalid private record changes")
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	unlock, err := dirlock.Lock(s.Dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err = dirlock.MkdirAll(filepath.Join(s.Dir, "records"), 0700); err != nil {
		return "", err
	}
	root := parent
	if parent != "" {
		if _, err = t.load(parent); err != nil {
			return "", err
		}
	}
	for _, c := range ordered {
		root, err = t.change(root, c, 0)
		if err != nil {
			return "", err
		}
	}
	if err = t.flush(root); err != nil {
		return "", err
	}
	return root, nil
}

// Get verifies its lookup path and returns an owned value.
func (s RecordStore) Get(ctx context.Context, root, key string) ([]byte, RecordCost, error) {
	t := s.transaction(ctx)
	if !validRecordRoot(root) {
		return nil, t.cost, fmt.Errorf("invalid root")
	}
	for depth := 0; root != ""; depth++ {
		if depth > 128 {
			return nil, t.cost, fmt.Errorf("private record tree too deep")
		}
		n, err := t.load(root)
		if err != nil {
			return nil, t.cost, err
		}
		if key == n.Key {
			return append([]byte(nil), n.Value...), t.cost, nil
		}
		if key < n.Key {
			root = n.Left
		} else {
			root = n.Right
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, t.cost, err
	}
	return nil, t.cost, ErrRecordMissing
}

// Audit is explicitly corpus-wide; normal delta admission is not integrated yet.
func (s RecordStore) Audit(ctx context.Context, root string) error {
	if !validRecordRoot(root) {
		return fmt.Errorf("invalid root")
	}
	t := s.transaction(ctx)
	var walk func(string, string, string, string, int) error
	walk = func(r, low, high, priority string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r == "" {
			return nil
		}
		if depth > 128 {
			return fmt.Errorf("private record tree too deep")
		}
		n, err := t.load(r)
		if err != nil {
			return err
		}
		p := recordPriority(n.Key)
		if (low != "" && n.Key <= low) || (high != "" && n.Key >= high) || (priority != "" && p <= priority) {
			return fmt.Errorf("private record ordering corrupt")
		}
		if err = walk(n.Left, low, n.Key, p, depth+1); err != nil {
			return err
		}
		return walk(n.Right, n.Key, high, p, depth+1)
	}
	return walk(root, "", "", "", 0)
}

// Head reads only the small durable pointer; callers audit/admit its closure.
func (s RecordStore) Head(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f, err := os.Open(filepath.Join(s.Dir, "records-head"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 66))
	if err != nil {
		return "", err
	}
	root := strings.TrimSuffix(string(b), "\n")
	if !validRecordRoot(root) || string(b) != root+"\n" {
		return "", fmt.Errorf("invalid private record head")
	}
	return root, nil
}

// CompareAndSwap uses full admission for now, then atomically installs the root.
// Durable unreachable objects from cancellation are harmless and retained.
func (s RecordStore) CompareAndSwap(ctx context.Context, parent, next string) error {
	if !validRecordRoot(parent) || !validRecordRoot(next) {
		return fmt.Errorf("invalid private record root")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	unlock, err := dirlock.Lock(s.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	head, err := s.Head(ctx)
	if err != nil {
		return err
	}
	if head != parent {
		return ErrRecordConflict
	}
	if err = s.Audit(ctx, next); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return s.writeAtomic(filepath.Join(s.Dir, "records-head"), []byte(next+"\n"))
}
