// address_db.go
//
// Builds a searchable SQLite database of NSW addresses from an extracted
// G-NAF pipe-separated (PSV) release.
//
// Setup (once):
//
//	go mod init gnafbuild
//	go get modernc.org/sqlite
//
// Run:
//
//	go run build_address_db.go <extracted_gnaf_folder> [output.db]
//
// modernc.org/sqlite is a pure Go driver, so no C compiler is needed.
package main

import (
	"bufio"
	"database/sql"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const driverName = "sqlite"

// Table name -> columns to keep from NSW_<TABLE>_psv.psv
var tables = []struct {
	name string
	cols []string
}{
	{"ADDRESS_DETAIL", []string{
		"ADDRESS_DETAIL_PID", "DATE_RETIRED", "FLAT_NUMBER", "NUMBER_FIRST",
		"NUMBER_FIRST_SUFFIX", "NUMBER_LAST", "STREET_LOCALITY_PID",
		"LOCALITY_PID", "ALIAS_PRINCIPAL", "POSTCODE",
	}},
	{"STREET_LOCALITY", []string{"STREET_LOCALITY_PID", "STREET_NAME", "STREET_TYPE_CODE"}},
	{"LOCALITY", []string{"LOCALITY_PID", "LOCALITY_NAME"}},
	{"ADDRESS_DEFAULT_GEOCODE", []string{"ADDRESS_DETAIL_PID", "DATE_RETIRED", "LONGITUDE", "LATITUDE"}},
}

const joinSQL = `
CREATE TABLE address AS
SELECT d.ADDRESS_DETAIL_PID  AS pid,
       d.FLAT_NUMBER         AS flat_number,
       d.NUMBER_FIRST        AS number_first,
       d.NUMBER_FIRST_SUFFIX AS number_suffix,
       d.NUMBER_LAST         AS number_last,
       s.STREET_NAME         AS street_name,
       s.STREET_TYPE_CODE    AS street_type,
       l.LOCALITY_NAME       AS locality,
       d.POSTCODE            AS postcode,
       CAST(g.LATITUDE  AS REAL) AS lat,
       CAST(g.LONGITUDE AS REAL) AS lon
FROM raw_address_detail d
JOIN raw_street_locality s ON s.STREET_LOCALITY_PID = d.STREET_LOCALITY_PID
JOIN raw_locality l        ON l.LOCALITY_PID = d.LOCALITY_PID
JOIN raw_address_default_geocode g ON g.ADDRESS_DETAIL_PID = d.ADDRESS_DETAIL_PID
WHERE d.DATE_RETIRED IS NULL
  AND g.DATE_RETIRED IS NULL
  AND d.ALIAS_PRINCIPAL = 'P';

CREATE INDEX idx_addr_postcode ON address(postcode);
CREATE INDEX idx_addr_street   ON address(street_name, number_first);
CREATE INDEX idx_addr_locality ON address(locality);

DROP TABLE raw_address_detail;
DROP TABLE raw_street_locality;
DROP TABLE raw_locality;
DROP TABLE raw_address_default_geocode;
`

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: go run address_db.go <extracted_gnaf_folder> [output.db]")
	}
	root := os.Args[1]
	out := "nsw_addresses.db"
	if len(os.Args) > 2 {
		out = os.Args[2]
	}
	_ = os.Remove(out)

	db, err := sql.Open(driverName, out)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	// One connection so the PRAGMAs below apply to every statement.
	db.SetMaxOpenConns(1)
	// The database is rebuilt from scratch each run, so favour speed over durability.
	for _, p := range []string{"PRAGMA journal_mode=OFF", "PRAGMA synchronous=OFF"} {
		if _, err := db.Exec(p); err != nil {
			log.Fatal(err)
		}
	}

	for _, t := range tables {
		path, err := findFile(root, fmt.Sprintf("NSW_%s_psv.psv", t.name))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Loading %s ...\n", filepath.Base(path))
		n, err := loadTable(db, path, "raw_"+strings.ToLower(t.name), t.cols)
		if err != nil {
			log.Fatalf("%s: %v", t.name, err)
		}
		fmt.Printf("  %d rows\n", n)
	}

	fmt.Println("Joining tables ...")
	if _, err := db.Exec(joinSQL); err != nil {
		log.Fatal(err)
	}

	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM address").Scan(&count); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Done. %d NSW addresses written to %s\n", count, out)

	rows, err := db.Query("SELECT pid, number_first, street_name, street_type, locality, postcode, lat, lon FROM address LIMIT 3")
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var pid, num, street, stype, loc, pc sql.NullString
		var lat, lon sql.NullFloat64
		if err := rows.Scan(&pid, &num, &street, &stype, &loc, &pc, &lat, &lon); err != nil {
			log.Fatal(err)
		}
		fmt.Println(pid.String, num.String, street.String, stype.String, loc.String, pc.String, lat.Float64, lon.Float64)
	}
}

// findFile searches root for a file with the given name, ignoring case.
func findFile(root, name string) (string, error) {
	var found string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.EqualFold(d.Name(), name) {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("could not find %s under %s", name, root)
	}
	return found, nil
}

// loadTable streams a PSV file into a new SQLite table, keeping only cols.
// Empty fields are stored as NULL.
func loadTable(db *sql.DB, path, table string, cols []string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)

	if !sc.Scan() {
		return 0, fmt.Errorf("empty file")
	}
	header := strings.Split(strings.TrimRight(sc.Text(), "\r\n"), "|")
	pos := make(map[string]int, len(header))
	for i, h := range header {
		pos[strings.TrimSpace(h)] = i
	}
	idx := make([]int, len(cols))
	for i, c := range cols {
		p, ok := pos[c]
		if !ok {
			return 0, fmt.Errorf("column %s not found in header", c)
		}
		idx[i] = p
	}

	defs := make([]string, len(cols))
	marks := make([]string, len(cols))
	for i, c := range cols {
		defs[i] = c + " TEXT"
		marks[i] = "?"
	}
	if _, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (%s)", table, strings.Join(defs, ", "))); err != nil {
		return 0, err
	}
	insertSQL := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(cols, ", "), strings.Join(marks, ", "))

	const batch = 200000
	total := 0
	args := make([]any, len(cols))

	var tx *sql.Tx
	var stmt *sql.Stmt
	begin := func() error {
		var err error
		if tx, err = db.Begin(); err != nil {
			return err
		}
		stmt, err = tx.Prepare(insertSQL)
		return err
	}
	commit := func() error {
		if stmt != nil {
			stmt.Close()
		}
		if tx != nil {
			return tx.Commit()
		}
		return nil
	}

	if err := begin(); err != nil {
		return 0, err
	}
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r\n")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "|")
		for i, p := range idx {
			if p < len(fields) && fields[p] != "" {
				args[i] = fields[p]
			} else {
				args[i] = nil
			}
		}
		if _, err := stmt.Exec(args...); err != nil {
			return total, err
		}
		total++
		if total%batch == 0 {
			if err := commit(); err != nil {
				return total, err
			}
			if err := begin(); err != nil {
				return total, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return total, err
	}
	return total, commit()
}