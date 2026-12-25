/*-
 * Copyright (c) 2021, F5 Networks, Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package sqlite

import (
	"database/sql"
	"fmt"
	"os"

	"github.com/F5Networks/f5-ipam-controller/pkg/utils"

	log "github.com/F5Networks/f5-ipam-controller/pkg/vlogger"
	_ "github.com/mattn/go-sqlite3"
)

type DBStore struct {
	db *sql.DB
}

const (
	ALLOCATED = 0
	AVAILABLE = 1

	dbFileName = "/app/ipamdb/cis_ipam.sqlite3"

	ReferenceLength = 16
)

type StoreProvider interface {
	CreateTables() bool
	InsertIPs(ips []string, ipamLabel string)
	DisplayIPRecords()

	AllocateIP(ipamLabel, reference string) string
	ReleaseIP(ip string)
	GetIPAddressFromARecord(ipamLabel, hostname string) string
	GetIPAddressFromReference(ipamLabel, reference string) string

	CreateARecord(hostname, ipAddr string) bool
	DeleteARecord(hostname, ipAddr string) bool

	GetLabelMap() map[string]string
	AddLabel(label, ipRange string) bool
	RemoveLabel(label string) bool
	CleanUpLabel(label string, ipRange string)
}

func fileExists(name string) bool {
	if _, err := os.Stat(name); err != nil {
		if os.IsNotExist(err) {
			log.Debugf("[STORE] Creating IPAM DB file in mount path")
			file, err := os.OpenFile(name, os.O_CREATE, 0660)
			if err != nil {
				log.Errorf("[STORE] Unable to create IPAM DB file: %v", err)
			}
			defer func() {
				if err == nil {
					_ = file.Close()
				}
			}()
			return err == nil
		} else if os.IsPermission(err) {
			log.Errorf("[STORE] Unable to read IPAM DB file due to permission issue: %v", err)
		} else {
			log.Errorf("[STORE] Unable to verify IPAM DB file: %v", err)
		}
		return false
	}
	log.Debugf("[STORE] Using IPAM DB file from mount path")
	return true
}

func NewStore() StoreProvider {
	return NewStoreWithPath(dbFileName)
}

// NewStoreWithPath initializes the SQLite backed store at dbFile.
func NewStoreWithPath(dbFile string) StoreProvider {
	if !fileExists(dbFile) {
		return nil
	}
	dsn := "file:" + dbFile + "?cache=shared&mode=rw"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		log.Errorf("[STORE] Unable to Initialise DB, %v", err)
		return nil
	}

	err = db.Ping()
	if err != nil {
		log.Errorf("[STORE] Unable to Establish Connection to DB, %v", err)
		return nil
	}

	store := &DBStore{db: db}
	if !store.CreateTables() {
		return nil
	}

	return store
}

func (store *DBStore) executeStatement(stmt string, params ...interface{}) error {
	statement, err := store.db.Prepare(stmt)
	if err != nil {
		return err
	}
	_, err = statement.Exec(params...)
	if err != nil {
		return err
	}
	return nil
}

func (store *DBStore) CreateTables() bool {
	// Create `label_map` table
	err := store.executeStatement(
		`CREATE TABLE IF NOT EXISTS label_map (
		"ipam_label" TEXT PRIMARY KEY,
		"range" TEXT
	  );`,
	)
	if err != nil {
		log.Errorf("[STORE] Unable to Create  Table 'label_map' in Database")
		return false
	}

	err = store.executeStatement(
		`CREATE TABLE IF NOT EXISTS ipaddress_range (
		"ipaddress" TEXT PRIMARY KEY,
		"status" INT,
		"ipam_label" TEXT,
        "reference" TEXT UNIQUE
	  );`,
	)
	if err != nil {
		log.Errorf("[STORE] Unable to Create Table 'ipaddress_range' in Database. Error %v", err)
		return false
	}

	err = store.executeStatement(
		`CREATE TABLE IF NOT EXISTS a_records (
		"ipaddress" TEXT PRIMARY_KEY,
		"hostname" TEXT
	  );`,
	)
	if err != nil {
		log.Errorf("[STORE] Unable to Create Table 'a_records' in Database: %v", err)
		return false
	}

	return true
}

func (store *DBStore) InsertIPs(ips []string, ipamLabel string) {
	for _, ip := range ips {
		if utils.IsIPV4Addr(ip) {
			ip = utils.Ipv4ToPaddedString(ip)
		}
		var exists int

		queryString := fmt.Sprintf(
			"SELECT COUNT(ipaddress) FROM ipaddress_range where ipaddress=\"%s\" AND ipam_label=\"%s\"",
			ip,
			ipamLabel,
		)
		err := store.db.QueryRow(queryString).Scan(&exists)
		if err == sql.ErrNoRows || exists == 1 {
			log.Debugf("[STORE] IP Address %s already allocated, skipping insert", ip)
			continue
		} else if err != nil {
			log.Errorf("[STORE] Unable to query Table 'ipaddress_range': %v", err)
			continue
		}
		err = store.executeStatement(
			`INSERT INTO ipaddress_range(ipaddress, status, ipam_label, reference) VALUES (?, ?, ?, ?)`,
			ip, AVAILABLE, ipamLabel, utils.RandomString(ReferenceLength))
		if err != nil {
			log.Errorf("[STORE] Unable to Insert row in Table 'ipaddress_range': %v", err)
		}
	}
}

func (store *DBStore) DisplayIPRecords() {

	row, err := store.db.Query("SELECT * FROM ipaddress_range")
	if err != nil && err != sql.ErrNoRows {
		log.Errorf("%v", err)
	}
	columns, err := row.Columns()
	if err != nil {
		log.Errorf("err : %v", err)
	}
	log.Debugf("[STORE] %v", columns)
	defer row.Close()
	for row.Next() {
		var ipaddress string
		var status int
		var ipamLabel string
		var ref string
		row.Scan(&ipaddress, &status, &ipamLabel, &ref)
		ipaddress = utils.PaddedStringToIPV4(ipaddress)
		log.Debugf("[STORE] %v %v %v %v", ipaddress, status, ipamLabel, ref)
	}
}

func (store *DBStore) AllocateIP(ipamLabel, reference string) string {
	var ipaddress string

	queryString := fmt.Sprintf(
		"SELECT ipaddress FROM ipaddress_range where status=%d AND ipam_label=\"%s\" order by ipaddress ASC limit 1",
		AVAILABLE,
		ipamLabel,
	)
	err := store.db.QueryRow(queryString).Scan(&ipaddress)
	if err != nil {
		log.Infof("[STORE] No Available IP Addresses to Allocate: %v", err)
		return ""
	}

	allocateIPSql := fmt.Sprintf("UPDATE ipaddress_range set status=%d, reference=\"%s\" WHERE ipaddress=?",
		ALLOCATED,
		reference,
	)
	err = store.executeStatement(allocateIPSql, ipaddress)
	if err != nil {
		log.Errorf("[STORE] Unable to update row in Table 'ipaddress_range': %v", err)
	}
	ipaddress = utils.PaddedStringToIPV4(ipaddress)
	return ipaddress
}

func (store *DBStore) GetIPAddressFromARecord(ipamLabel, hostname string) string {
	var ipaddress string
	var status int

	queryString := fmt.Sprintf(
		"SELECT ipaddress FROM a_records where hostname=\"%s\" order by ipaddress ASC limit 1",
		hostname,
	)
	err := store.db.QueryRow(queryString).Scan(&ipaddress)
	if err != nil {
		return ""
	}

	queryString = fmt.Sprintf("SELECT status FROM ipaddress_range where ipaddress=\"%s\" AND ipam_label=\"%s\" order by ipaddress ASC LIMIT 1",
		ipaddress,
		ipamLabel,
	)
	err = store.db.QueryRow(queryString).Scan(&status)
	if err != nil {
		log.Errorf("Unable to fetch IPAddress from 'A' record %s with error %v", err)
		return ""
	} else if status == AVAILABLE {
		return ""
	}
	ipaddress = utils.PaddedStringToIPV4(ipaddress)

	return ipaddress
}

func (store *DBStore) GetIPAddressFromReference(ipamLabel, reference string) string {
	var ipaddress string
	var status int

	queryString := fmt.Sprintf("SELECT ipaddress, status FROM ipaddress_range where reference=\"%s\" AND ipam_label=\"%s\" order by ipaddress ASC limit 1",
		reference,
		ipamLabel,
	)
	err := store.db.QueryRow(queryString).Scan(&ipaddress, &status)
	if err != nil {
		if err != sql.ErrNoRows {
			log.Errorf("Unable to fetch IPAddress for host %s with error %v", reference, err)
		}
		return ""
	}
	if status == AVAILABLE {
		return ""
	}
	ipaddress = utils.PaddedStringToIPV4(ipaddress)

	return ipaddress
}

func (store *DBStore) ReleaseIP(ip string) {
	if utils.IsIPV4Addr(ip) {
		ip = utils.Ipv4ToPaddedString(ip)
	}
	deallocateIPSql := fmt.Sprintf("UPDATE ipaddress_range set status=%d, reference=\"%s\" where ipaddress=?",
		AVAILABLE,
		utils.RandomString(ReferenceLength),
	)

	err := store.executeStatement(deallocateIPSql, ip)
	if err != nil {
		log.Errorf("[STORE] Unable to update row in Table 'ipaddress_range': %v", err)
	}
}

func (store *DBStore) CreateARecord(hostname, ipAddr string) bool {
	if utils.IsIPV4Addr(ipAddr) {
		ipAddr = utils.Ipv4ToPaddedString(ipAddr)
	}

	insertARecordSQL := `INSERT INTO a_records(ipaddress, hostname) VALUES (?, ?)`

	err := store.executeStatement(insertARecordSQL, ipAddr, hostname)
	if err != nil {
		log.Errorf("[STORE] Unable to Insert row in Table 'a_records': %v", err)
		return false
	}
	return true
}

func (store *DBStore) DeleteARecord(hostname, ipAddr string) bool {
	if utils.IsIPV4Addr(ipAddr) {
		ipAddr = utils.Ipv4ToPaddedString(ipAddr)
	}
	deleteARecord := "DELETE FROM a_records WHERE ipaddress=? AND hostname=?"

	err := store.executeStatement(deleteARecord, ipAddr, hostname)
	if err != nil {
		log.Errorf("[STORE] Unable to Delete row from Table 'a_records': %v", err)
		return false
	}
	return true
}

func (store *DBStore) GetLabelMap() map[string]string {
	rangeMap := make(map[string]string)
	rows, err := store.db.Query("SELECT ipam_label, range FROM label_map")
	if err != nil {
		log.Errorf("[STORE] Unable to fetch labels from Table 'label_map': %v", err)
	} else {
		for rows.Next() {
			var ipamLabel string
			var ipamRange string
			if err := rows.Scan(&ipamLabel, &ipamRange); err != nil {
				log.Errorf("[STORE] Unable to scan row from Table 'label_map': %v", err)
				continue
			}
			rangeMap[ipamLabel] = ipamRange
		}
		rows.Close()
	}

	// Labels added by versions whose AddLabel never persisted them only exist in
	// ipaddress_range. Report them with an empty range so Init reconciles them
	// against the configured ip-range instead of leaving their rows orphaned.
	rows, err = store.db.Query("SELECT DISTINCT ipam_label FROM ipaddress_range")
	if err != nil {
		log.Errorf("[STORE] Unable to fetch labels from Table 'ipaddress_range': %v", err)
		return rangeMap
	}
	defer rows.Close()
	for rows.Next() {
		var ipamLabel string
		if err := rows.Scan(&ipamLabel); err != nil {
			log.Errorf("[STORE] Unable to scan row from Table 'ipaddress_range': %v", err)
			continue
		}
		if _, ok := rangeMap[ipamLabel]; !ok {
			rangeMap[ipamLabel] = ""
		}
	}

	return rangeMap
}

func (store *DBStore) AddLabel(label, ipRange string) bool {
	var existingRange string
	err := store.db.QueryRow(
		`SELECT range FROM label_map WHERE ipam_label=?`,
		label,
	).Scan(&existingRange)
	switch {
	case err == sql.ErrNoRows:
		err = store.executeStatement(
			`INSERT INTO label_map(ipam_label, range) VALUES (?, ?)`,
			label,
			ipRange,
		)
		if err != nil {
			log.Errorf("[STORE] Unable to Insert row in Table 'label_map': %v", err)
			return false
		}
	case err != nil:
		log.Errorf("[STORE] Unable to fetch label %s with error %v", label, err)
		return false
	case existingRange != ipRange:
		err = store.executeStatement(
			`UPDATE label_map SET range=? WHERE ipam_label=?`,
			ipRange,
			label,
		)
		if err != nil {
			log.Errorf("[STORE] Unable to Update ip range for label %s in Table 'label_map': %v", label, err)
			return false
		}
	}
	return true
}

func (store *DBStore) RemoveLabel(label string) bool {
	err := store.executeStatement(
		"DELETE FROM label_map WHERE ipam_label=?",
		label,
	)
	if err != nil {
		log.Errorf("[STORE] Unable to Delete label: %v: %v", label, err)
		return false
	}
	return true
}

// CleanUpLabel performs DELETE CASCADE of associated rows in all tables
// TODO: Should be replaced by standard DB cascade deletion
func (store *DBStore) CleanUpLabel(label string, ipRange string) {
	var queryString string

	if ipRange == "" {
		queryString = fmt.Sprintf("SELECT ipaddress FROM ipaddress_range WHERE ipam_label = \"%s\"", label)
	} else {
		queryString = fmt.Sprintf("SELECT ipaddress FROM ipaddress_range WHERE ipam_label = \"%s\" AND status = %d", label, AVAILABLE)
	}
	row, err := store.db.Query(queryString)
	if err != nil {
		log.Debugf("[STORE] %v", err)
	}

	defer row.Close()
	for row.Next() {
		var ipAddr string

		err = row.Scan(&ipAddr)
		if err != nil {
			continue
		}
		_ = store.executeStatement(
			"DELETE FROM a_records WHERE ipaddress=?",
			ipAddr,
		)
	}
	if ipRange == "" {
		_ = store.executeStatement(
			"DELETE FROM ipaddress_range WHERE ipam_label=?",
			label,
		)
		_ = store.RemoveLabel(label)
	} else {
		_ = store.executeStatement(
			"DELETE FROM ipaddress_range WHERE ipam_label=? AND status=?",
			label,
			AVAILABLE,
		)
	}
}
