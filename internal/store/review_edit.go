package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// ErrBadState is returned when an upload is not in a status that allows the
// operation (only uploads in review or already published can be corrected or
// published).
var ErrBadState = errors.New("upload is not in a status that allows this")

// reviewable reports whether the corrections and the publication apply to
// an upload in this status.
func reviewable(status string) bool {
	return status == UploadReview || status == UploadPublished
}

// UploadEdit is what a correction of an upload sees inside its transaction:
// the upload, its stored extraction (the correction changes it in place) and
// the catalog, read and extended in the same transaction.
type UploadEdit struct {
	Upload     Upload
	Extraction *Extraction

	tx      pgx.Tx
	adminID *int64
}

// Zones lists every zone.
func (e *UploadEdit) Zones(ctx context.Context) ([]Zone, error) { return loadZones(ctx, e.tx) }

// Employees lists every employee.
func (e *UploadEdit) Employees(ctx context.Context) ([]Employee, error) {
	return loadEmployees(ctx, e.tx, EmployeeFilter{})
}

// CreateZone adds an active zone at the end of the list and audits it.
// ErrDuplicate means the name is taken.
func (e *UploadEdit) CreateZone(ctx context.Context, name string) (Zone, error) {
	z, err := scanZone(e.tx.QueryRow(ctx,
		"INSERT INTO zones (name, sort_order, active) "+
			"SELECT $1::text, coalesce(max(sort_order), 0) + 1, true FROM zones RETURNING "+zoneColumns, name))
	if err != nil {
		return Zone{}, mapPgErr(fmt.Errorf("insert zone: %w", err))
	}
	err = insertAudit(ctx, e.tx, AuditEntry{AdminID: e.adminID, Action: "config.zone.create", Target: target("zone", z.ID), Detail: z})
	return z, err
}

// CreateEmployee adds an active employee and audits it. ErrDuplicate means
// the zone already has that name.
func (e *UploadEdit) CreateEmployee(ctx context.Context, zoneID int64, name string) (Employee, error) {
	x, err := scanEmployee(e.tx.QueryRow(ctx,
		"INSERT INTO employees (zone_id, display_name, normalized_name, aliases, active) VALUES ($1, $2, $3, '{}', true) RETURNING "+employeeColumns,
		zoneID, name, schedule.NormalizeName(name)))
	if err != nil {
		return Employee{}, mapPgErr(fmt.Errorf("insert employee: %w", err))
	}
	err = insertAudit(ctx, e.tx, AuditEntry{AdminID: e.adminID, Action: "config.employee.create", Target: target("employee", x.ID), Detail: employeeAudit(x)})
	return x, err
}

// EditUpload runs edit on an upload in review (or published, to prepare a
// republication) and stores what it leaves in Extraction and Upload.WeekStart,
// together with its audit entry, in one transaction. The upload row is locked,
// so two corrections never overwrite each other. edit returns the detail of
// the audit entry; when it fails nothing is stored. ErrNotFound means the
// upload does not exist and ErrBadState that it is in another status.
func (s *Store) EditUpload(ctx context.Context, id int64, adminID *int64, action string,
	edit func(ctx context.Context, e *UploadEdit) (detail any, err error)) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		up, err := scanUpload(tx.QueryRow(ctx, "SELECT "+uploadColumns+" FROM uploads WHERE id = $1 FOR UPDATE", id))
		if err != nil {
			return notFoundOr(err, "lock upload")
		}
		if !reviewable(up.Status) {
			return ErrBadState
		}
		ex, err := loadExtraction(ctx, tx, id)
		if err != nil {
			return err
		}
		e := &UploadEdit{Upload: up, Extraction: &ex, tx: tx, adminID: adminID}
		detail, err := edit(ctx, e)
		if err != nil {
			return err
		}
		if err := replaceExtraction(ctx, tx, id, ex); err != nil {
			return err
		}
		if !e.Upload.WeekStart.Equal(up.WeekStart) {
			if _, err := tx.Exec(ctx, "UPDATE uploads SET week_start = $2 WHERE id = $1", id, e.Upload.WeekStart.Format(time.DateOnly)); err != nil {
				return fmt.Errorf("update upload week: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE uploads SET updated_at = now() WHERE id = $1", id); err != nil {
			return fmt.Errorf("touch upload: %w", err)
		}
		return insertAudit(ctx, tx, AuditEntry{AdminID: adminID, Action: action, Target: target("upload", id), Detail: detail})
	})
	return mapPgErr(err)
}

// QueuePublish checks that the upload can be published, calls enqueue to add
// the publish job inside the same transaction and audits the request.
// ErrNotFound means the upload does not exist and ErrBadState that it is in
// another status.
func (s *Store) QueuePublish(ctx context.Context, id int64, adminID *int64, enqueue func(ctx context.Context, tx pgx.Tx) error) error {
	return s.queuePublish(ctx, id, adminID, "upload.publish.request", false, enqueue)
}

// QueueAutoPublish is QueuePublish for a publication the extraction decided by
// itself (auto_publish): it is audited as upload.auto_publish and the upload
// stays marked auto_published until an admin publishes it again.
func (s *Store) QueueAutoPublish(ctx context.Context, id int64, adminID *int64, enqueue func(ctx context.Context, tx pgx.Tx) error) error {
	return s.queuePublish(ctx, id, adminID, "upload.auto_publish", true, enqueue)
}

func (s *Store) queuePublish(ctx context.Context, id int64, adminID *int64, action string, auto bool,
	enqueue func(ctx context.Context, tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, "SELECT status FROM uploads WHERE id = $1 FOR UPDATE", id).Scan(&status); err != nil {
			return notFoundOr(err, "lock upload")
		}
		if !reviewable(status) {
			return ErrBadState
		}
		if _, err := tx.Exec(ctx, "UPDATE uploads SET auto_published = $2 WHERE id = $1", id, auto); err != nil {
			return fmt.Errorf("mark upload auto_published: %w", err)
		}
		if err := enqueue(ctx, tx); err != nil {
			return fmt.Errorf("enqueue publish: %w", err)
		}
		return insertAudit(ctx, tx, AuditEntry{AdminID: adminID, Action: action, Target: target("upload", id)})
	})
}
