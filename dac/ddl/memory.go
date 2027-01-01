package ddl

import (
	"fmt"
	"slices"

	"github.com/radix29/gosqlpackage/dac/model"
)

// inMemory tells of a memory-optimized table or table type.
func inMemory(e *model.Element) bool { return isTrue(e, "IsMemoryOptimized") }

// inlineParts is the keys and indexes of each memory-optimized table. They are in its CREATE TABLE: the server
// takes no such table without an index, nor one that keeps its rows without a primary key, and makes the table
// anew for each that comes later. Other constraints have statements of their own, as for any table.
func inlineParts(g *Generator, m *model.Model) map[*model.Element][]*model.Element {
	out := map[*model.Element][]*model.Element{}
	for _, e := range m.Elements {
		if t := g.inlineIn(e); t != nil {
			out[t] = append(out[t], e)
		}
	}
	return out
}

// inlineIn is the memory-optimized table whose statement has the key or index e; nil for all else.
func (g *Generator) inlineIn(e *model.Element) *model.Element {
	if e.Type == "SqlStatistic" {
		return nil
	}
	if t := g.indexed(e); t != nil && inMemory(t) {
		return t
	}
	return nil
}

// inlinePart writes a key or an index of a memory-optimized table for its CREATE TABLE.
func (b *builder) inlinePart(e *model.Element) string {
	switch e.Type {
	case "SqlPrimaryKeyConstraint":
		if k, ok := view[model.PrimaryKey](b, e); ok {
			b.notInMemory(indexOptions{fillFactor: k.FillFactor, padded: k.IsPadded, ignoreDuplicates: k.DoIgnoreDuplicateKey, recompute: k.DoRecomputeStatistics,
				sequential: k.DoOptimizeForSequentialKey, incremental: k.DoIncrementalStatistics, compression: k.DataCompressionOptions, xmlCompression: k.XmlCompressionOptions},
				placement{k.Filegroup, k.PartitionScheme, k.PartitionColumn})
			return b.constraintName(e) + "PRIMARY KEY " + b.memoryKey(k.IsClustered, k.IsHash, k.BucketCount, k.ColumnSpecifications)
		}
	case "SqlUniqueConstraint":
		if k, ok := view[model.UniqueConstraint](b, e); ok {
			b.notInMemory(indexOptions{fillFactor: k.FillFactor, padded: k.IsPadded, ignoreDuplicates: k.DoIgnoreDuplicateKey, recompute: k.DoRecomputeStatistics,
				sequential: k.DoOptimizeForSequentialKey, compression: k.DataCompressionOptions, xmlCompression: k.XmlCompressionOptions},
				placement{k.Filegroup, k.PartitionScheme, k.PartitionColumn})
			return b.constraintName(e) + "UNIQUE " + b.memoryKey(k.IsClustered, k.IsHash, k.BucketCount, k.ColumnSpecifications)
		}
	case "SqlIndex":
		if x, ok := view[model.TableIndex](b, e); ok {
			b.notInMemory(indexOptions{fillFactor: x.FillFactor, padded: x.IsPadded, ignoreDuplicates: x.DoIgnoreDuplicateKey, recompute: x.DoRecomputeStatistics,
				sequential: x.DoOptimizeForSequentialKey, incremental: x.DoIncrementalStatistics, compression: x.DataCompressionOptions, xmlCompression: x.XmlCompressionOptions},
				placement{x.Filegroup, x.PartitionScheme, x.PartitionColumn})
			b.refuse(len(x.IncludedColumns) > 0, "included columns on a memory-optimized table")
			b.refuse(x.FilterPredicate.Text != "", "a filtered index on a memory-optimized table")
			b.refuse(x.IsDisabled, "a disabled index on a memory-optimized table")
			unique := ""
			if x.IsUnique {
				unique = "UNIQUE "
			}
			return "INDEX " + b.quotedLast(x.Name) + " " + unique + b.memoryKey(x.IsClustered, x.IsHash, x.BucketCount, x.ColumnSpecifications)
		}
	case "SqlColumnStoreIndex":
		if x, ok := view[model.ColumnStoreIndex](b, e); ok {
			b.notInMemory(indexOptions{recompute: true, compression: x.DataCompressionOptions}, placement{x.Filegroup, x.PartitionScheme, x.PartitionColumn})
			b.refuse(!x.IsClustered, "a nonclustered columnstore index on a memory-optimized table")
			b.refuse(len(x.OrderedColumns) > 0, "an ordered columnstore index on a memory-optimized table")
			b.refuse(x.FilterPredicate.Text != "", "a filtered index on a memory-optimized table")
			b.refuse(x.IsDisabled, "a disabled index on a memory-optimized table")
			var options []string
			if x.CompressionDelay != 0 {
				options = append(options, fmt.Sprintf("COMPRESSION_DELAY = %d", x.CompressionDelay))
			}
			return "INDEX " + b.quotedLast(x.Name) + " CLUSTERED COLUMNSTORE" + with(options)
		}
	default:
		b.unsupported("a %s on a memory-optimized table", e.Type)
	}
	return ""
}

// memoryKey is what a key and an index in memory have in common. Extract gives the number of buckets that the
// server made of the one asked for, the next power of two: it stays as it is.
func (b *builder) memoryKey(isClustered, isHash bool, buckets int, cols []model.IndexedColumn) string {
	b.refuse(isClustered, "a clustered index on a memory-optimized table")
	return b.hashed(isHash, buckets, cols)
}

// hashed is the columns of an index, and its buckets if it has any.
func (b *builder) hashed(isHash bool, buckets int, cols []model.IndexedColumn) string {
	if !isHash {
		if buckets != 0 {
			b.invalid("an index with buckets that is no hash index")
		}
		return "NONCLUSTERED (" + b.keyColumns(cols) + ")"
	}
	if buckets <= 0 {
		b.invalid("a hash index of %d buckets", buckets)
	}
	if slices.ContainsFunc(cols, func(c model.IndexedColumn) bool { return !c.IsAscending }) {
		b.invalid("a hash index with an order")
	}
	return fmt.Sprintf("NONCLUSTERED HASH (%s) WITH (BUCKET_COUNT = %d)", b.keyColumns(cols), buckets)
}

// notInMemory refuses what the server does not take for an index in memory. Extract says of each that it has no
// row and page locks, which the server does not take either.
func (b *builder) notInMemory(o indexOptions, p placement) {
	o.rowLocks, o.pageLocks = true, true
	for _, s := range b.indexOptions(o) {
		b.unsupported("%s on a memory-optimized table", s)
	}
	b.refuse(p != placement{}, "a place for an index of a memory-optimized table")
}
