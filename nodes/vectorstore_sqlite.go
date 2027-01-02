// The vector store on SQLite: what makes RAG run on the default install.
//
// SQLite has no vector type and no ANN index, so this store keeps each
// embedding as a BLOB of little-endian float32 values and answers a search by
// comparing the query with every vector in one tenant's collection (exact,
// brute-force cosine). That is a deliberate fit for the tier, not a pgvector
// replacement:
//
//   - A search costs time in proportion to the collection: every vector is
//     read and compared. The work is bounded in memory, not in time. Rows are
//     read in pages of sqliteVectorScanPage, only the best topK candidates are
//     kept in a heap, and contents are fetched for those winners alone, so a
//     search holds one page plus topK rows however large the collection is.
//   - SQLite serves the whole install through one connection. The scan gives
//     that connection back between pages so other work interleaves, but a
//     search still competes with every other query on the server.
//   - In practice that suits collections up to a few tens of thousands of
//     chunks: on a developer laptop one search took about 0.1 s over 10,000
//     vectors of 1,536 dimensions and about 0.4 s over 50,000. Beyond that,
//     PostgreSQL with pgvector is the scale path: its indexes do not read
//     every vector.
package nodes

import (
	"bytes"
	"container/heap"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// sqliteVectorDocumentsTable is the table migration 000035 creates.
const sqliteVectorDocumentsTable = "vector_store_documents"

// sqliteVectorScanPage is how many vectors one page of a search reads before
// the connection is handed back.
const sqliteVectorScanPage = 256

// VectorCollectionClearer is the optional half of a store that can empty one
// collection, which insert's Clear Store option needs.
type VectorCollectionClearer interface {
	ClearCollection(ctx context.Context, tenant, collection string) error
	// checkShape is asked first: a collection that cannot be stored again is
	// not cleared.
	checkShape(dimension int, distance, indexType string) error
}

// SQLiteVectorStore is the VectorStore over the install's own SQLite
// database. Every statement names the tenant in its WHERE clause, so one
// tenant's collection name can never address another tenant's rows.
type SQLiteVectorStore struct {
	db     *sql.DB
	prefix string
}

// NewSQLiteVectorStore binds the store to the internal database and the table
// prefix the migration runner applied.
func NewSQLiteVectorStore(db *sql.DB, prefix string) *SQLiteVectorStore {
	return &SQLiteVectorStore{db: db, prefix: prefix}
}

// CheckAvailable implements VectorAvailability. The table ships with every
// SQLite install, so there is nothing to probe.
func (store *SQLiteVectorStore) CheckAvailable(_ context.Context) error {
	return nil
}

func (store *SQLiteVectorStore) collectionsTable() string {
	return quote(store.prefix + "vector_collections")
}

func (store *SQLiteVectorStore) documentsTable() string {
	return quote(store.prefix + sqliteVectorDocumentsTable)
}

// sqliteQuerier is the part of *sql.DB and *sql.Tx a collection read needs.
type sqliteQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// findCollection reads one tenant's collection row. found is false when the
// tenant has no collection of that name.
func (store *SQLiteVectorStore) findCollection(ctx context.Context, db sqliteQuerier, tenant, name string) (VectorCollection, bool, error) {
	collection := VectorCollection{}
	var dimension int64
	err := db.QueryRowContext(ctx,
		`SELECT "id", "dimension", "distance", "index_type", "table_name" FROM `+store.collectionsTable()+` WHERE "tenant_id" = ? AND "name" = ?`,
		tenant, name).Scan(&collection.ID, &dimension, &collection.Distance, &collection.IndexType, &collection.TableName)
	if err == sql.ErrNoRows {
		return VectorCollection{}, false, nil
	}
	if err != nil {
		return VectorCollection{}, false, err
	}
	collection.Dimension = int(dimension)
	return collection, true, nil
}

// existingCollection is findCollection for the operations that need the
// collection to be there.
func (store *SQLiteVectorStore) existingCollection(ctx context.Context, tenant, name string) (VectorCollection, error) {
	collection, found, err := store.findCollection(ctx, store.db, tenant, name)
	if err != nil {
		return VectorCollection{}, err
	}
	if !found {
		return VectorCollection{}, fmt.Errorf("collection %q does not exist", name)
	}
	return collection, nil
}

// checkShape reports a collection this store cannot hold.
func (store *SQLiteVectorStore) checkShape(dimension int, distance, indexType string) error {
	if dimension <= 0 {
		return fmt.Errorf("dimension must be a positive number")
	}
	if err := checkVectorDistance(distance); err != nil {
		return err
	}
	if distance != VectorDistanceCosine {
		return fmt.Errorf("the vector store on SQLite searches by %s distance only, not %s; PostgreSQL with pgvector offers the other distances", VectorDistanceCosine, distance)
	}
	return checkVectorIndexType(indexType)
}

// EnsureCollection implements VectorStore. The dimension is recorded with the
// collection and every later insert and search is checked against it. Any
// positive dimension is accepted, because nothing here is indexed by width.
// The index type is validated and recorded but never compared: this store has
// no index to build.
func (store *SQLiteVectorStore) EnsureCollection(ctx context.Context, tenant, name string, dimension int, distance, indexType string) (VectorCollection, error) {
	if strings.TrimSpace(tenant) == "" {
		return VectorCollection{}, fmt.Errorf("tenant is required")
	}
	if strings.TrimSpace(name) == "" {
		return VectorCollection{}, fmt.Errorf("collection is required")
	}
	if err := store.checkShape(dimension, distance, indexType); err != nil {
		return VectorCollection{}, err
	}
	match := func(collection VectorCollection) (VectorCollection, error) {
		if collection.Dimension != dimension {
			return VectorCollection{}, fmt.Errorf("collection %q already holds %d-dimensional vectors, not %d-dimensional ones", name, collection.Dimension, dimension)
		}
		return collection, nil
	}
	if collection, found, err := store.findCollection(ctx, store.db, tenant, name); err != nil {
		return VectorCollection{}, err
	} else if found {
		return match(collection)
	}
	id, err := workflow.NewID("vec")
	if err != nil {
		return VectorCollection{}, err
	}
	now := time.Now().UTC()
	_, err = store.db.ExecContext(ctx,
		`INSERT INTO `+store.collectionsTable()+` ("id", "tenant_id", "name", "dimension", "distance", "index_type", "table_name", "created_at", "updated_at") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, tenant, name, dimension, distance, indexType, sqliteVectorDocumentsTable, now, now)
	if err != nil {
		// Another process sharing the file may have created it first. The row
		// is re-read rather than the error inspected, as the PostgreSQL store
		// does: a genuine failure re-reads as absent and returns its error.
		if collection, found, readErr := store.findCollection(ctx, store.db, tenant, name); readErr == nil && found {
			return match(collection)
		}
		return VectorCollection{}, err
	}
	return VectorCollection{ID: id, Dimension: dimension, Distance: distance, IndexType: indexType, TableName: sqliteVectorDocumentsTable}, nil
}

// encodeVector packs one embedding as little-endian float32 values, four
// bytes a dimension. A value float32 cannot hold is refused, never stored as
// an infinity that would poison every later comparison.
func encodeVector(embedding []float64) ([]byte, error) {
	encoded := make([]byte, 4*len(embedding))
	for index, value := range embedding {
		narrowed := float32(value)
		if math.IsNaN(value) || math.IsInf(float64(narrowed), 0) {
			return nil, fmt.Errorf("value %d of the vector is not a finite 32-bit number", index+1)
		}
		binary.LittleEndian.PutUint32(encoded[4*index:], math.Float32bits(narrowed))
	}
	return encoded, nil
}

// Insert implements VectorStore. The whole batch commits or none of it does.
func (store *SQLiteVectorStore) Insert(ctx context.Context, tenant, collection string, documents []VectorDocument) error {
	if len(documents) == 0 {
		return fmt.Errorf("at least one document is required")
	}
	if len(documents[0].Embedding) == 0 {
		return fmt.Errorf("item 1 carries no vector")
	}
	record, err := store.existingCollection(ctx, tenant, collection)
	if err != nil {
		return err
	}
	type row struct {
		id, content, metadata string
		embedding             []byte
	}
	rows := make([]row, 0, len(documents))
	for index, document := range documents {
		if len(document.Embedding) != record.Dimension {
			return fmt.Errorf("item %d carries a %d-dimensional vector but collection %q holds %d-dimensional vectors", index+1, len(document.Embedding), collection, record.Dimension)
		}
		embedding, err := encodeVector(document.Embedding)
		if err != nil {
			return fmt.Errorf("item %d: %w", index+1, err)
		}
		metadata, err := json.Marshal(vectorMetadata(document.Metadata))
		if err != nil {
			return fmt.Errorf("item %d has metadata that does not encode as JSON: %w", index+1, err)
		}
		id := strings.TrimSpace(document.ID)
		if id == "" {
			if id, err = workflow.NewID("vecdoc"); err != nil {
				return err
			}
		}
		rows = append(rows, row{id: id, content: document.Content, metadata: string(metadata), embedding: embedding})
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Undoes a partial write on any early return. After Commit it is a no-op
	// that reports sql.ErrTxDone, which is not a failure worth surfacing.
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	for index, row := range rows {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO `+store.documentsTable()+` ("tenant_id", "collection_id", "id", "content", "metadata", "embedding", "created_at") VALUES (?, ?, ?, ?, ?, ?, ?)`,
			tenant, record.ID, row.id, row.content, row.metadata, row.embedding, now); err != nil {
			return fmt.Errorf("item %d could not be inserted: %w", index+1, err)
		}
	}
	return tx.Commit()
}

// vectorCandidate is one scanned document: its id and how far it is from the
// query.
type vectorCandidate struct {
	id       string
	distance float64
}

// worseThan orders candidates: farther first, and by id between equals so the
// same search always returns the same rows.
func (candidate vectorCandidate) worseThan(other vectorCandidate) bool {
	if candidate.distance != other.distance {
		return candidate.distance > other.distance
	}
	return candidate.id > other.id
}

// candidateHeap keeps the worst kept candidate on top, so a scan replaces it
// in O(log k) when it meets a better one.
type candidateHeap []vectorCandidate

func (h candidateHeap) Len() int           { return len(h) }
func (h candidateHeap) Less(i, j int) bool { return h[i].worseThan(h[j]) }
func (h candidateHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *candidateHeap) Push(x any)        { *h = append(*h, x.(vectorCandidate)) }
func (h *candidateHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]
	return last
}

// cosineDistance compares a stored blob with the query: 0 for the same
// direction, 1 for unrelated, 2 for opposite, as pgvector's cosine operator
// reports it. A vector with no length has no direction, so it reads as
// unrelated instead of as a NaN.
func cosineDistance(query []float32, queryNorm float64, encoded []byte) float64 {
	var dot, norm float64
	for index, component := range query {
		value := float64(math.Float32frombits(binary.LittleEndian.Uint32(encoded[4*index:])))
		dot += float64(component) * value
		norm += value * value
	}
	if queryNorm == 0 || norm == 0 {
		return 1
	}
	return 1 - dot/(queryNorm*math.Sqrt(norm))
}

// Search implements VectorStore: an exact scan of one tenant's collection.
func (store *SQLiteVectorStore) Search(ctx context.Context, tenant, collection string, query []float64, topK int, filter map[string]any) ([]VectorMatch, error) {
	if len(query) == 0 {
		return nil, fmt.Errorf("the query vector is empty")
	}
	if topK <= 0 {
		topK = DefaultVectorTopK
	}
	if topK > MaxVectorTopK {
		topK = MaxVectorTopK
	}
	record, err := store.existingCollection(ctx, tenant, collection)
	if err != nil {
		return nil, err
	}
	if len(query) != record.Dimension {
		return nil, fmt.Errorf("the query carries a %d-dimensional vector but collection %q holds %d-dimensional vectors", len(query), collection, record.Dimension)
	}
	narrowed := make([]float32, len(query))
	var queryNorm float64
	for index, value := range query {
		narrowed[index] = float32(value)
		queryNorm += float64(narrowed[index]) * float64(narrowed[index])
	}
	queryNorm = math.Sqrt(queryNorm)

	best := &candidateHeap{}
	after, more := "", true
	for more {
		if after, more, err = store.scanPage(ctx, tenant, record, collection, after, narrowed, queryNorm, topK, filter, best); err != nil {
			return nil, err
		}
	}
	candidates := []vectorCandidate(*best)
	sort.Slice(candidates, func(i, j int) bool { return candidates[j].worseThan(candidates[i]) })
	return store.loadMatches(ctx, tenant, record, candidates)
}

// scanPage compares one page of the collection with the query, in id order
// after the given id, and reports the last id it read and whether another
// page may follow. Its rows are closed before it returns, which hands the
// connection back.
func (store *SQLiteVectorStore) scanPage(ctx context.Context, tenant string, record VectorCollection, name, after string, query []float32, queryNorm float64, topK int, filter map[string]any, best *candidateHeap) (string, bool, error) {
	columns := `"id", "embedding"`
	if len(filter) > 0 {
		columns += `, "metadata"`
	}
	rows, err := store.db.QueryContext(ctx,
		`SELECT `+columns+` FROM `+store.documentsTable()+` WHERE "tenant_id" = ? AND "collection_id" = ? AND "id" > ? ORDER BY "id" LIMIT ?`,
		tenant, record.ID, after, sqliteVectorScanPage)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	read := 0
	for rows.Next() {
		var id string
		var embedding, metadata sql.RawBytes
		targets := []any{&id, &embedding}
		if len(filter) > 0 {
			targets = append(targets, &metadata)
		}
		if err := rows.Scan(targets...); err != nil {
			return "", false, err
		}
		read++
		after = id
		if len(embedding) != 4*record.Dimension {
			return "", false, fmt.Errorf("document %q holds a %d-byte vector, but collection %q stores %d-dimensional vectors of %d bytes", id, len(embedding), name, record.Dimension, 4*record.Dimension)
		}
		if len(filter) > 0 {
			var decoded map[string]any
			if err := json.Unmarshal(metadata, &decoded); err != nil {
				return "", false, fmt.Errorf("document %q carries metadata that does not decode as JSON: %w", id, err)
			}
			if !jsonContains(decoded, filter) {
				continue
			}
		}
		candidate := vectorCandidate{id: id, distance: cosineDistance(query, queryNorm, embedding)}
		if best.Len() < topK {
			heap.Push(best, candidate)
		} else if (*best)[0].worseThan(candidate) {
			(*best)[0] = candidate
			heap.Fix(best, 0)
		}
	}
	if err := rows.Err(); err != nil {
		return "", false, err
	}
	return after, read == sqliteVectorScanPage, nil
}

// loadMatches reads the content and metadata of the winning candidates, in
// their ranked order. A document deleted since the scan is left out.
func (store *SQLiteVectorStore) loadMatches(ctx context.Context, tenant string, record VectorCollection, candidates []vectorCandidate) ([]VectorMatch, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	arguments := []any{tenant, record.ID}
	for _, candidate := range candidates {
		arguments = append(arguments, candidate.id)
	}
	rows, err := store.db.QueryContext(ctx,
		`SELECT "id", "content", "metadata" FROM `+store.documentsTable()+` WHERE "tenant_id" = ? AND "collection_id" = ? AND "id" IN (`+sqlitePlaceholders(len(candidates))+`)`,
		arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	loaded := make(map[string]VectorMatch, len(candidates))
	for rows.Next() {
		match := VectorMatch{}
		var metadata []byte
		if err := rows.Scan(&match.ID, &match.Content, &metadata); err != nil {
			return nil, err
		}
		match.Metadata = map[string]any{}
		if err := json.Unmarshal(metadata, &match.Metadata); err != nil {
			return nil, fmt.Errorf("document %q carries metadata that does not decode as JSON: %w", match.ID, err)
		}
		loaded[match.ID] = match
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	matches := make([]VectorMatch, 0, len(candidates))
	for _, candidate := range candidates {
		if match, found := loaded[candidate.id]; found {
			match.Distance = candidate.distance
			matches = append(matches, match)
		}
	}
	return matches, nil
}

// sqlitePlaceholders writes count comma-separated ? markers.
func sqlitePlaceholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

// jsonContains reports whether a decoded JSON value contains another, as
// PostgreSQL's jsonb @> does for the metadata filter there: an object contains
// an object whose every key it holds with a containing value, an array
// contains an array whose every element one of its own contains, and anything
// else must be equal.
func jsonContains(value, want any) bool {
	switch wanted := want.(type) {
	case map[string]any:
		object, ok := value.(map[string]any)
		if !ok {
			return false
		}
		for key, inner := range wanted {
			held, present := object[key]
			if !present || !jsonContains(held, inner) {
				return false
			}
		}
		return true
	case []any:
		array, ok := value.([]any)
		if !ok {
			return false
		}
		for _, inner := range wanted {
			contained := false
			for _, element := range array {
				if jsonContains(element, inner) {
					contained = true
					break
				}
			}
			if !contained {
				return false
			}
		}
		return true
	default:
		return jsonScalarEqual(value, want)
	}
}

// jsonScalarEqual compares two scalars by their JSON encoding, so a filter
// built in Go with an int matches the float64 a decoded document holds.
func jsonScalarEqual(left, right any) bool {
	if reflect.DeepEqual(left, right) {
		return true
	}
	encodedLeft, errLeft := json.Marshal(left)
	encodedRight, errRight := json.Marshal(right)
	return errLeft == nil && errRight == nil && bytes.Equal(encodedLeft, encodedRight)
}

// Delete implements VectorStore.
func (store *SQLiteVectorStore) Delete(ctx context.Context, tenant, collection string, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, fmt.Errorf("at least one document id is required")
	}
	record, err := store.existingCollection(ctx, tenant, collection)
	if err != nil {
		return 0, err
	}
	arguments := []any{tenant, record.ID}
	for _, id := range ids {
		arguments = append(arguments, id)
	}
	result, err := store.db.ExecContext(ctx,
		`DELETE FROM `+store.documentsTable()+` WHERE "tenant_id" = ? AND "collection_id" = ? AND "id" IN (`+sqlitePlaceholders(len(ids))+`)`,
		arguments...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ClearCollection implements VectorCollectionClearer: the tenant's documents
// in the collection go, and so does its collection row, so the next insert
// may record a different dimension. A collection that does not exist is
// already clear.
func (store *SQLiteVectorStore) ClearCollection(ctx context.Context, tenant, collection string) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Undoes a partial write on any early return. After Commit it is a no-op
	// that reports sql.ErrTxDone, which is not a failure worth surfacing.
	defer func() { _ = tx.Rollback() }()
	record, found, err := store.findCollection(ctx, tx, tenant, collection)
	if err != nil || !found {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM `+store.documentsTable()+` WHERE "tenant_id" = ? AND "collection_id" = ?`, tenant, record.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM `+store.collectionsTable()+` WHERE "tenant_id" = ? AND "id" = ?`, tenant, record.ID); err != nil {
		return err
	}
	return tx.Commit()
}
