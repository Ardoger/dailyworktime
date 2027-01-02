package jobs

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/vision"
	"github.com/Ardoger/dailyworktime/internal/workflow"
)

// extractAttempts bounds the retries of an extraction: each one may cost a
// vision call.
const extractAttempts = 3

// msgExtractFailed is what the admin sees when an extraction gives up; the
// cause stays in the server log.
const msgExtractFailed = "no se pudo procesar la imagen; vuelve a subirla o revisa el registro del servidor"

// msgReaderUnavailable tells the admin why the text was not read when the
// text reader cannot run on the server (Tesseract missing or failing).
const msgReaderUnavailable = "El lector de texto (OCR) no está disponible en el servidor: instala Tesseract " +
	"(tesseract-ocr y tesseract-ocr-spa) o revisa TESSERACT_PATH. Mientras tanto, captura el texto en la revisión."

// msgNothingRead tells the admin that the reader found no table to read, so
// the upload waits in review for a manual capture.
const msgNothingRead = "No se detectó la tabla del horario, así que no se leyó nada de la imagen. " +
	"Revisa que sea la imagen correcta y captura el horario a mano en la revisión."

const failTimeout = 10 * time.Second

// gridReader is a text reader that reads the cells of the grid the extractor
// already found (ocr.Reader); it needs the grid and the rules' statuses.
type gridReader interface {
	ReadGrid(ctx context.Context, img image.Image, grid *extract.Grid, rules schedule.Rules) (*vision.Result, error)
}

// uploadStore is the part of the store the extract worker needs.
type uploadStore interface {
	TransitionUpload(ctx context.Context, id int64, from []string, to, errMsg string) error
	Upload(ctx context.Context, id int64) (store.Upload, error)
	LoadRules(ctx context.Context) (schedule.Rules, error)
	workflow.CatalogSource
	CompleteExtraction(ctx context.Context, id int64, ex store.Extraction) error
	QueueAutoPublish(ctx context.Context, id int64, adminID *int64, enqueue func(ctx context.Context, tx pgx.Tx) error) error
}

// Originals reads the uploaded images; *os.Root on STORAGE_DIR implements it.
type Originals interface {
	ReadFile(name string) ([]byte, error)
}

// permanentError is a failure no retry can fix (a missing or undecodable
// original, nothing readable in the image).
type permanentError struct{ err error }

func (e permanentError) Error() string { return e.err.Error() }
func (e permanentError) Unwrap() error { return e.err }

func permanent(format string, a ...any) error { return permanentError{fmt.Errorf(format, a...)} }

// ExtractArgs is the extract job of one upload.
type ExtractArgs struct {
	UploadID int64 `json:"upload_id"`
}

// Kind names the job in river_job.
func (ExtractArgs) Kind() string { return "extract" }

// InsertOpts sets the attempts of every extract job.
func (ExtractArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: extractAttempts}
}

type extractWorker struct {
	river.WorkerDefaults[ExtractArgs]
	store     uploadStore
	originals Originals
	extractor extract.Extractor
	reader    vision.Reader
	logger    *slog.Logger
	// enqueuePublish adds the publish job inside the auto-publish transaction;
	// nil turns auto publishing off.
	enqueuePublish func(ctx context.Context, tx pgx.Tx, uploadID, adminID int64) error
}

// Work moves the upload from queued to extracting, extracts it and leaves it
// in review. When the last attempt fails, or the failure is permanent, the
// upload is marked failed with a generic message and the cause is logged.
func (w *extractWorker) Work(ctx context.Context, job *river.Job[ExtractArgs]) error {
	id := job.Args.UploadID
	err := w.store.TransitionUpload(ctx, id, []string{store.UploadQueued, store.UploadExtracting}, store.UploadExtracting, "")
	if errors.Is(err, store.ErrNotFound) {
		// Deleted, or already past extraction (a retry after success).
		w.logger.WarnContext(ctx, "extract: upload is gone or not waiting", "upload_id", id)
		return nil
	}
	if err == nil {
		err = w.extract(ctx, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		// It left extracting while we worked (deleted or moved on).
		w.logger.WarnContext(ctx, "extract: upload changed during extraction", "upload_id", id)
		return nil
	}
	var perm permanentError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &perm):
		w.fail(ctx, id, err)
		return river.JobCancel(err)
	case job.Attempt >= job.MaxAttempts:
		w.fail(ctx, id, err)
	}
	return err
}

// extract reads the original, finds the grid and reads the text, merges
// both, computes the draft and stores it, leaving the upload in review.
func (w *extractWorker) extract(ctx context.Context, id int64) error {
	up, err := w.store.Upload(ctx, id)
	if err != nil {
		return fmt.Errorf("read upload: %w", err)
	}
	if w.originals == nil {
		return permanent("no storage configured")
	}
	data, err := w.originals.ReadFile(up.FilePath)
	if err != nil {
		return permanent("read original: %w", err)
	}
	img, err := extract.Decode(data)
	if err != nil {
		return permanent("decode original: %w", err)
	}
	rules, err := w.store.LoadRules(ctx)
	if err != nil {
		return err
	}
	cat, err := w.catalog(ctx)
	if err != nil {
		return err
	}

	var grid *extract.Grid
	if w.extractor != nil {
		grid, err = w.extractor.Extract(ctx, img, rules)
		switch {
		case errors.Is(err, extract.ErrNoTable):
			w.logger.WarnContext(ctx, "extract: no grid found", "upload_id", id, "error", err)
			grid = nil
		case err != nil:
			return fmt.Errorf("extract grid: %w", err)
		}
	}

	var read *vision.Result
	var readWarning string
	gr, onGrid := w.reader.(gridReader)
	switch {
	case w.reader == nil:
		w.logger.WarnContext(ctx, "extract: no text reader configured", "upload_id", id)
	case onGrid && grid == nil:
		// The OCR reader crops the grid's cells: without a grid it has nothing to read.
		w.logger.WarnContext(ctx, "extract: text not read without a grid", "upload_id", id)
	default:
		if onGrid {
			read, err = gr.ReadGrid(ctx, img, grid, rules)
		} else {
			read, err = w.reader.Read(ctx, data)
		}
		switch {
		case vision.NeedsReview(err):
			// A person has to capture the text; the grid still helps.
			w.logger.WarnContext(ctx, "extract: text not read", "upload_id", id, "error", err)
			read = nil
			if errors.Is(err, vision.ErrUnavailable) {
				readWarning = msgReaderUnavailable
			}
		case err != nil:
			return fmt.Errorf("read text: %w", err)
		}
	}
	if grid == nil && read == nil && !onGrid {
		return permanent("neither the grid nor the text could be read")
	}

	res := review.Merge(grid, read, cat, rules)
	if grid == nil && read == nil {
		// OCR with no grid: nothing was read, but the admin can still capture
		// the schedule by hand next to the original, so it is not a failure.
		readWarning = msgNothingRead
	}
	if readWarning != "" {
		res.Warnings = append(res.Warnings, readWarning)
	}
	ex := toExtraction(res)
	if err := w.store.CompleteExtraction(ctx, id, ex); err != nil {
		return err
	}
	w.autoPublish(ctx, up, ex, rules)
	return nil
}

// autoPublish queues the publication of the extraction just saved when the
// auto_publish setting is on and nothing is pending (workflow.AutoPublishable).
// It never fails the job: the extraction is already saved, and an upload that
// could not be queued simply waits in review.
func (w *extractWorker) autoPublish(ctx context.Context, up store.Upload, ex store.Extraction, rules schedule.Rules) {
	if w.enqueuePublish == nil {
		return
	}
	st, err := w.store.Settings(ctx)
	if err != nil || !st.AutoPublish {
		if err != nil {
			w.logger.ErrorContext(ctx, "extract: read settings for auto publish", "upload_id", up.ID, "error", err)
		}
		return
	}
	cat, err := workflow.LoadCatalog(ctx, w.store)
	if err == nil {
		var ok bool
		if ok, err = workflow.AutoPublishable(up.WeekStart, up.ID, ex, cat, rules); err == nil && !ok {
			return
		}
	}
	if err == nil {
		var admin int64
		if up.UploadedBy != nil {
			admin = *up.UploadedBy
		}
		err = w.store.QueueAutoPublish(ctx, up.ID, up.UploadedBy, func(ctx context.Context, tx pgx.Tx) error {
			return w.enqueuePublish(ctx, tx, up.ID, admin)
		})
	}
	if err != nil {
		w.logger.ErrorContext(ctx, "extract: auto publish", "upload_id", up.ID, "error", err)
	}
}

func (w *extractWorker) catalog(ctx context.Context) (review.Catalog, error) {
	zones, err := w.store.Zones(ctx)
	if err != nil {
		return review.Catalog{}, err
	}
	emps, err := w.store.Employees(ctx, store.EmployeeFilter{})
	if err != nil {
		return review.Catalog{}, err
	}
	st, err := w.store.Settings(ctx)
	if err != nil {
		return review.Catalog{}, err
	}
	cat := review.Catalog{IncludeInactiveZones: st.IncludeInactiveZones}
	for _, z := range zones {
		cat.Zones = append(cat.Zones, review.Zone{ID: z.ID, Name: z.Name, Active: z.Active})
	}
	for _, e := range emps {
		cat.Employees = append(cat.Employees, review.Employee{ID: e.ID, ZoneID: e.ZoneID, Name: e.DisplayName, Aliases: e.Aliases, Active: e.Active})
	}
	return cat, nil
}

// toExtraction maps the merged upload to its stored form.
func toExtraction(res review.Result) store.Extraction {
	ex := store.Extraction{Warnings: res.Warnings}
	for _, r := range res.Rows {
		row := store.UploadRow{
			Index: r.Index, Kind: r.Kind, RawName: r.RawName, ZoneName: r.ZoneName,
			ZoneID: r.ZoneID, EmployeeID: r.EmployeeID, Proposal: r.Proposal, Warnings: r.Warnings,
		}
		for _, c := range r.Cells {
			cell := store.UploadCell{
				Day: int(c.Day), RawText: c.RawText, ColorHex: c.ColorHex, MutatorCode: c.MutatorCode,
				Confidence: c.Confidence, ParseError: c.ParseError, Warnings: c.Warnings,
			}
			if d := c.Draft; d != nil {
				cell.DraftKind, cell.StatusCode, cell.Note = string(d.Kind), d.StatusCode, d.Note
				if d.Entry != nil {
					cell.Entry = new(int(*d.Entry))
				}
				if d.Lunch != nil {
					cell.LunchStart, cell.LunchEnd = new(int(d.Lunch.Start)), new(int(d.Lunch.End))
					cell.LunchTentative = d.Lunch.Tentative
				}
			}
			row.Cells = append(row.Cells, cell)
		}
		ex.Rows = append(ex.Rows, row)
	}
	for _, c := range res.Conflicts {
		ex.Conflicts = append(ex.Conflicts, store.UploadConflict{
			ZoneName: c.Zone, ZoneID: c.ZoneID, Day: int(c.Day), Kind: string(c.Kind),
			Employees: c.Employees, Possible: c.Possible, Detail: c.Detail,
		})
	}
	return ex
}

// fail marks the upload failed. It uses its own deadline: the job's context
// may be the one that expired.
func (w *extractWorker) fail(ctx context.Context, id int64, cause error) {
	w.logger.ErrorContext(ctx, "extract: giving up", "upload_id", id, "error", cause)
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failTimeout)
	defer cancel()
	from := []string{store.UploadQueued, store.UploadExtracting}
	if err := w.store.TransitionUpload(fctx, id, from, store.UploadFailed, msgExtractFailed); err != nil {
		w.logger.ErrorContext(ctx, "extract: mark upload failed", "upload_id", id, "error", err)
	}
}
