package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pglogrepl"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

const prefix = "wal_race"

type fact struct {
	id, version int64
	recvAt      time.Time
}

func main() {
	dsn := flag.String("dsn", "host=127.0.0.1 port=5499 user=postgres dbname=postgres sslmode=disable", "connection string")
	writers := flag.Int("writers", 8, "concurrent writers, one row each")
	iters := flag.Int("iters", 2000, "updates per writer")
	delay := flag.Duration("delay", 0, "sleep before the consumer re-reads (the upisvc workaround)")
	forShare := flag.Bool("forshare", false, "consumer reads with FOR SHARE, which waits on the in-flight committer")
	flag.Parse()
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, *dsn)
	must(err)
	defer pool.Close()
	setup(ctx, pool, *writers)

	repl, err := pgconn.Connect(ctx, *dsn+" replication=database")
	must(err)
	slot := fmt.Sprintf("wal_race_%d", time.Now().UnixNano())
	_, err = pglogrepl.CreateReplicationSlot(ctx, repl, slot, "pgoutput", pglogrepl.CreateReplicationSlotOptions{Temporary: true})
	must(err)
	sysident, err := pglogrepl.IdentifySystem(ctx, repl)
	must(err)
	must(pglogrepl.StartReplication(ctx, repl, slot, sysident.XLogPos, pglogrepl.StartReplicationOptions{
		PluginArgs: []string{"proto_version '1'", "publication_names 'wal_race_pub'", "messages 'true'"},
	}))

	total := int64(*writers * *iters)
	facts := make(chan fact, 1024)
	go receive(ctx, repl, facts, total)

	var stale, checked atomic.Int64
	var maxLag atomic.Int64
	var wg sync.WaitGroup
	for c := 0; c < 4; c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range facts {
				if *delay > 0 {
					time.Sleep(*delay)
				}
				q := "SELECT version FROM txn WHERE id = $1"
				if *forShare {
					q += " FOR SHARE"
				}
				var v int64
				must(pool.QueryRow(ctx, q, f.id).Scan(&v))
				if v < f.version {
					stale.Add(1)
					for v < f.version {
						must(pool.QueryRow(ctx, "SELECT version FROM txn WHERE id = $1", f.id).Scan(&v))
					}
					lag := time.Since(f.recvAt)
					if int64(lag) > maxLag.Load() {
						maxLag.Store(int64(lag))
					}
					log.Printf("STALE id=%d fact_version=%d first_read_was_older, visible after %s", f.id, f.version, lag)
				}
				checked.Add(1)
			}
		}()
	}

	start := time.Now()
	var wwg sync.WaitGroup
	for w := 1; w <= *writers; w++ {
		wwg.Add(1)
		go func(id int64) {
			defer wwg.Done()
			for i := 0; i < *iters; i++ {
				saveAndEmit(ctx, pool, id)
			}
		}(int64(w))
	}
	wwg.Wait()
	wg.Wait()

	fmt.Printf("\nfacts=%d stale_reads=%d (%.3f%%) max_time_to_visible=%s elapsed=%s delay=%s\n",
		total, stale.Load(), 100*float64(stale.Load())/float64(total), time.Duration(maxLag.Load()), time.Since(start).Round(time.Millisecond), *delay)
}

func setup(ctx context.Context, pool *pgxpool.Pool, rows int) {
	_, err := pool.Exec(ctx, `
		DROP TABLE IF EXISTS txn;
		CREATE TABLE txn (id bigint PRIMARY KEY, version bigint NOT NULL);
		DROP PUBLICATION IF EXISTS wal_race_pub;
		CREATE PUBLICATION wal_race_pub;`)
	must(err)
	_, err = pool.Exec(ctx, "INSERT INTO txn SELECT g, 0 FROM generate_series(1, $1) g", rows)
	must(err)
}

// Mirrors upisvc repository.updateWithFact: row update and transactional
// logical message in one transaction.
func saveAndEmit(ctx context.Context, pool *pgxpool.Pool, id int64) {
	must(pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var v int64
		if err := tx.QueryRow(ctx, "UPDATE txn SET version = version + 1 WHERE id = $1 RETURNING version", id).Scan(&v); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "SELECT pg_logical_emit_message(true, $1, $2)", prefix, fmt.Sprintf("%d:%d", id, v))
		return err
	}))
}

func receive(ctx context.Context, conn *pgconn.PgConn, out chan<- fact, total int64) {
	defer close(out)
	var pos pglogrepl.LSN
	next := time.Now()
	for {
		if time.Now().After(next) {
			_ = pglogrepl.SendStandbyStatusUpdate(ctx, conn, pglogrepl.StandbyStatusUpdate{WALWritePosition: pos})
			next = time.Now().Add(time.Second)
		}
		rctx, cancel := context.WithDeadline(ctx, next)
		raw, err := conn.ReceiveMessage(rctx)
		cancel()
		if pgconn.Timeout(err) {
			continue
		}
		must(err)
		cd, ok := raw.(*pgproto3.CopyData)
		if !ok || len(cd.Data) == 0 || cd.Data[0] != pglogrepl.XLogDataByteID {
			continue
		}
		xld, err := pglogrepl.ParseXLogData(cd.Data[1:])
		must(err)
		pos = xld.WALStart + pglogrepl.LSN(len(xld.WALData))
		msg, err := pglogrepl.Parse(xld.WALData)
		must(err)
		m, ok := msg.(*pglogrepl.LogicalDecodingMessage)
		if !ok || m.Prefix != prefix {
			continue
		}
		parts := strings.SplitN(string(m.Content), ":", 2)
		id, _ := strconv.ParseInt(parts[0], 10, 64)
		v, _ := strconv.ParseInt(parts[1], 10, 64)
		out <- fact{id: id, version: v, recvAt: time.Now()}
		if total--; total == 0 {
			return
		}
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
