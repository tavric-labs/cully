package postgres

import (
	"context"
	"github.com/mcp-runtime/cully/internal/memory"
)

func (s *Store) uiState(ctx context.Context, owner string, in memory.UIInput) (memory.Result, error) {
	out := &memory.UIResult{}
	result := memory.Result{UI: out}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	if in.Write() {
		// Serialize appends with retention for this owner's bucket.
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))", owner, in.Bucket); err != nil {
			return result, err
		}
	}
	switch in.Action {
	case "replace":
		tag, e := tx.Exec(ctx, "UPDATE cully_ui_state SET payload=$4,seq=DEFAULT WHERE owner_subject=$1 AND bucket=$2 AND item=$3 AND seq=$5", owner, in.Bucket, in.Item, in.Payload, in.Expected)
		if e != nil {
			return result, e
		}
		out.Count = int(tag.RowsAffected())
	case "put", "insert", "append":
		sql := "INSERT INTO cully_ui_state(owner_subject,bucket,item,payload) VALUES($1,$2,$3,$4) ON CONFLICT(owner_subject,bucket,item) DO "
		if in.Action == "put" {
			sql += "UPDATE SET payload=excluded.payload, seq=DEFAULT"
		} else {
			sql += "NOTHING"
		}
		tag, e := tx.Exec(ctx, sql, owner, in.Bucket, in.Item, in.Payload)
		if e != nil {
			return result, e
		}
		out.Count = int(tag.RowsAffected())
		if in.Action == "append" && in.Keep > 0 {
			_, err = tx.Exec(ctx, "DELETE FROM cully_ui_state WHERE owner_subject=$1 AND bucket=$2 AND seq <= (SELECT seq FROM cully_ui_state WHERE owner_subject=$1 AND bucket=$2 ORDER BY seq DESC OFFSET $3 LIMIT 1)", owner, in.Bucket, in.Keep)
		}
	case "delete":
		_, err = tx.Exec(ctx, "DELETE FROM cully_ui_state WHERE owner_subject=$1 AND bucket=$2 AND item=$3", owner, in.Bucket, in.Item)
	case "clear":
		_, err = tx.Exec(ctx, "DELETE FROM cully_ui_state WHERE owner_subject=$1 AND bucket=$2", owner, in.Bucket)
	case "count":
		err = tx.QueryRow(ctx, "SELECT count(*) FROM cully_ui_state WHERE owner_subject=$1 AND bucket=$2", owner, in.Bucket).Scan(&out.Count)
	case "get", "list", "scan":
		rows, e := tx.Query(ctx, "SELECT bucket,item,payload,seq FROM cully_ui_state WHERE owner_subject=$1 AND ($2 OR bucket=$3) AND ($4 OR item=$5) AND seq>$6 ORDER BY seq LIMIT 101", owner, in.Action == "scan", in.Bucket, in.Action != "get", in.Item, in.After)
		if e != nil {
			return result, e
		}
		size := 0
		for rows.Next() {
			var r memory.UIRow
			if e = rows.Scan(&r.Bucket, &r.Item, &r.Payload, &r.Seq); e != nil {
				rows.Close()
				return result, e
			}
			size += len(r.Payload)
			if size > 1<<20 || len(out.Rows) == 100 {
				out.More = true
				break
			}
			out.Rows = append(out.Rows, r)
		}
		rows.Close()
		err = rows.Err()
	default:
		return result, memory.ErrInvalid
	}
	if err != nil {
		return result, err
	}
	return result, tx.Commit(ctx)
}
