package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/render"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Callback actions: the first byte of the button data, then ":" and an id.
const (
	actZone     = 'z'
	actEmployee = 'e'
	actApprove  = 'a'
	actReject   = 'r'
)

// maxCallbackData is Telegram's limit for button data.
const maxCallbackData = 64

const dateLayout = "02/01/2006"

// command answers a text message.
func (b *Bot) command(ctx context.Context, m *Message) {
	fields := strings.Fields(m.Text)
	if len(fields) == 0 {
		b.send(ctx, m.ChatID, msgUnknown, nil)
		return
	}
	name := strings.ToLower(fields[0])
	if i := strings.IndexByte(name, '@'); i > 0 {
		name = name[:i] // "/horario@ElBot"
	}
	switch name {
	case "/start", "/ayuda", "/help":
		b.help(ctx, m)
	case "/vincular":
		b.startLink(ctx, m.ChatID, m.From.ID)
	case "/horario":
		b.schedule(ctx, m, false)
	case "/siguiente":
		b.schedule(ctx, m, true)
	case "/desvincular":
		b.unlink(ctx, m)
	default:
		// "/sku 517262 1299" and the like, sent without the photo.
		if kind, _, _ := parseCaption(m.Text); kind != captionOther {
			b.send(ctx, m.ChatID, msgSKUFormat, nil)
			return
		}
		b.send(ctx, m.ChatID, msgUnknown, nil)
	}
}

func (b *Bot) help(ctx context.Context, m *Message) {
	text := msgHelp
	if _, err := b.st.AdminByTelegramUserID(ctx, m.From.ID); err == nil {
		text += msgHelpAdmin
	}
	b.send(ctx, m.ChatID, text, nil)
}

// linked tells the user about their active link, if they have one, and
// reports whether the caller must stop (also on a database error).
func (b *Bot) linked(ctx context.Context, chatID, userID int64) bool {
	l, err := b.st.ActiveTelegramLink(ctx, userID, b.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		return false
	case err != nil:
		b.internal(ctx, chatID, "read telegram link", err)
	case l.Status == store.LinkApproved:
		b.send(ctx, chatID, fmt.Sprintf(msgLinkApproved, l.EmployeeName, l.ZoneName), nil)
	default:
		b.send(ctx, chatID, fmt.Sprintf(msgLinkPending, l.EmployeeName, l.ZoneName), nil)
	}
	return true
}

// startLink offers the active zones as buttons.
func (b *Bot) startLink(ctx context.Context, chatID, userID int64) {
	if b.linked(ctx, chatID, userID) {
		return
	}
	zones, err := b.st.Zones(ctx)
	if err != nil {
		b.internal(ctx, chatID, "list zones", err)
		return
	}
	var keyboard [][]Button
	for _, z := range zones {
		if z.Active {
			keyboard = append(keyboard, []Button{{Text: z.Name, Data: callbackData(actZone, z.ID)}})
		}
	}
	if len(keyboard) == 0 {
		b.send(ctx, chatID, msgNoZones, nil)
		return
	}
	b.send(ctx, chatID, msgPickZone, keyboard)
}

// callback answers a button press. The data only says what was pressed; who
// may do it is decided from the sender and the database.
func (b *Bot) callback(ctx context.Context, c *Callback) {
	act, id, ok := parseCallback(c.Data)
	if !ok {
		b.logger.InfoContext(ctx, "telegram: invalid callback data", "user_id", c.From.ID, "length", len(c.Data))
		b.answer(ctx, c.ID, msgBadButton)
		return
	}
	switch act {
	case actZone:
		b.answer(ctx, c.ID, "")
		b.pickZone(ctx, c.From.ID, id)
	case actEmployee:
		b.answer(ctx, c.ID, "")
		b.pickEmployee(ctx, c.From, id)
	case actApprove, actReject:
		b.decide(ctx, c, id, act == actApprove)
	}
}

// pickZone offers the names of a zone that can still be linked. In a
// private chat the chat id is the user id.
func (b *Bot) pickZone(ctx context.Context, userID, zoneID int64) {
	if b.linked(ctx, userID, userID) {
		return
	}
	z, err := b.st.Zone(ctx, zoneID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !z.Active) {
		b.send(ctx, userID, msgBadButton, nil)
		return
	}
	if err != nil {
		b.internal(ctx, userID, "read zone", err)
		return
	}
	emps, err := b.st.LinkableEmployees(ctx, zoneID)
	if err != nil {
		b.internal(ctx, userID, "list linkable employees", err)
		return
	}
	if len(emps) == 0 {
		b.send(ctx, userID, msgNoNames, nil)
		return
	}
	keyboard := make([][]Button, 0, len(emps))
	for _, e := range emps {
		keyboard = append(keyboard, []Button{{Text: e.DisplayName, Data: callbackData(actEmployee, e.ID)}})
	}
	b.send(ctx, userID, msgPickName, keyboard)
}

// pickEmployee stores the pending request and sends it to the admins.
func (b *Bot) pickEmployee(ctx context.Context, from User, employeeID int64) {
	if b.linked(ctx, from.ID, from.ID) {
		return
	}
	now := b.now()
	l, err := b.st.RequestTelegramLink(ctx, store.TelegramLink{
		EmployeeID: employeeID, TelegramUserID: from.ID, ChatID: from.ID, RequestedAt: now, ExpiresAt: now.Add(LinkTTL),
	})
	switch {
	case errors.Is(err, store.ErrLinkUnavailable):
		b.send(ctx, from.ID, msgNameTaken, nil)
		return
	case errors.Is(err, store.ErrDuplicate):
		b.linked(ctx, from.ID, from.ID)
		return
	case err != nil:
		b.internal(ctx, from.ID, "request telegram link", err)
		return
	}
	b.logger.InfoContext(ctx, "telegram: link requested", "link_id", l.ID, "employee_id", l.EmployeeID, "user_id", from.ID)
	b.send(ctx, from.ID, fmt.Sprintf(msgRequestSent, l.EmployeeName, l.ZoneName), nil)
	b.notifyAdmins(ctx, l, from)
}

// notifyAdmins sends the request, with its buttons, to every admin that has
// a Telegram user.
func (b *Bot) notifyAdmins(ctx context.Context, l store.TelegramLink, from User) {
	admins, err := b.st.ListAdmins(ctx)
	if err != nil {
		b.logger.ErrorContext(ctx, "telegram: list admins", "error", err)
		return
	}
	text := fmt.Sprintf(msgLinkRequest, l.ID, from.Name, from.ID, l.EmployeeName, l.ZoneName,
		l.ExpiresAt.In(b.location(ctx)).Format(dateLayout+" 15:04"))
	keyboard := [][]Button{{
		{Text: msgApprove, Data: callbackData(actApprove, l.ID)},
		{Text: msgReject, Data: callbackData(actReject, l.ID)},
	}}
	sent := 0
	for _, a := range admins {
		if a.TelegramUserID != nil {
			b.send(ctx, *a.TelegramUserID, text, keyboard)
			sent++
		}
	}
	if sent == 0 {
		b.logger.WarnContext(ctx, "telegram: no admin has a Telegram user to review the link request", "link_id", l.ID)
	}
}

// decide approves or rejects a request. Only an admin may, and only while
// the request is pending and has not expired; the store audits it.
func (b *Bot) decide(ctx context.Context, c *Callback, linkID int64, approve bool) {
	admin, err := b.st.AdminByTelegramUserID(ctx, c.From.ID)
	if errors.Is(err, store.ErrNotFound) {
		b.logger.WarnContext(ctx, "telegram: link decision by a non-admin", "user_id", c.From.ID, "link_id", linkID)
		b.answer(ctx, c.ID, msgNotAllowed)
		return
	}
	if err != nil {
		b.logger.ErrorContext(ctx, "telegram: read admin", "error", err)
		b.answer(ctx, c.ID, msgInternal)
		return
	}
	l, err := b.st.DecideTelegramLink(ctx, linkID, admin.ID, approve, "telegram", b.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		b.answer(ctx, c.ID, msgLinkGone)
		return
	case errors.Is(err, store.ErrLinkNotPending):
		b.answer(ctx, c.ID, msgLinkDecided)
		return
	case errors.Is(err, store.ErrLinkExpired):
		b.answer(ctx, c.ID, msgLinkExpired)
		return
	case errors.Is(err, store.ErrDuplicate):
		b.answer(ctx, c.ID, msgEmployeeTaken)
		return
	case err != nil:
		b.logger.ErrorContext(ctx, "telegram: decide link", "link_id", linkID, "error", err)
		b.answer(ctx, c.ID, msgInternal)
		return
	}
	verdict, notice := msgRejected, msgLinkNo
	if approve {
		verdict, notice = msgApproved, msgLinkOK
	}
	b.logger.InfoContext(ctx, "telegram: link decided", "link_id", l.ID, "status", l.Status, "admin_id", admin.ID)
	b.answer(ctx, c.ID, verdict)
	b.send(ctx, c.From.ID, fmt.Sprintf(msgDecidedAdmin, l.ID, strings.ToLower(verdict), l.EmployeeName, l.ZoneName), nil)
	b.send(ctx, l.ChatID, fmt.Sprintf(notice, l.EmployeeName), nil)
}

// NotifyLink tells the employee about a decision an admin made on the web:
// approved, rejected or ended. A failure is only logged.
func (b *Bot) NotifyLink(ctx context.Context, l store.TelegramLink) {
	var text string
	switch l.Status {
	case store.LinkApproved:
		text = msgLinkOK
	case store.LinkRejected:
		text = msgLinkNo
	case store.LinkRevoked:
		text = msgLinkEnded
	default:
		return
	}
	b.send(ctx, l.ChatID, fmt.Sprintf(text, l.EmployeeName), nil)
}

// unlink ends the user's link or cancels their pending request.
func (b *Bot) unlink(ctx context.Context, m *Message) {
	l, err := b.st.RevokeTelegramLink(ctx, m.From.ID, b.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		b.send(ctx, m.ChatID, msgNothingToUnlink, nil)
	case err != nil:
		b.internal(ctx, m.ChatID, "revoke telegram link", err)
	default:
		b.logger.InfoContext(ctx, "telegram: link revoked by the user", "link_id", l.ID, "user_id", m.From.ID)
		b.send(ctx, m.ChatID, fmt.Sprintf(msgUnlinked, l.EmployeeName), nil)
	}
}

// linkedEmployee returns the approved link of the sender and its employee,
// who must be active. Otherwise it tells them what to do and ok is false.
func (b *Bot) linkedEmployee(ctx context.Context, m *Message) (l store.TelegramLink, emp store.Employee, ok bool) {
	l, err := b.st.ActiveTelegramLink(ctx, m.From.ID, b.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		b.send(ctx, m.ChatID, msgNotLinked, nil)
		return l, emp, false
	case err != nil:
		b.internal(ctx, m.ChatID, "read telegram link", err)
		return l, emp, false
	case l.Status != store.LinkApproved:
		b.send(ctx, m.ChatID, fmt.Sprintf(msgLinkPending, l.EmployeeName, l.ZoneName), nil)
		return l, emp, false
	}
	emp, err = b.st.Employee(ctx, l.EmployeeID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		b.internal(ctx, m.ChatID, "read employee", err)
		return l, emp, false
	}
	if err != nil || !emp.Active {
		b.send(ctx, m.ChatID, msgNotLinked, nil)
		return l, emp, false
	}
	return l, emp, true
}

// schedule sends the PNG of the user's current or next week, only with an
// approved link.
func (b *Bot) schedule(ctx context.Context, m *Message, next bool) {
	l, emp, ok := b.linkedEmployee(ctx, m)
	if !ok {
		return
	}
	week, err := b.week(ctx, next)
	if err != nil {
		b.internal(ctx, m.ChatID, "compute week", err)
		return
	}
	if b.renders == nil {
		b.send(ctx, m.ChatID, msgNoSchedule, nil)
		return
	}
	name, err := b.renders.EnsureEmployee(ctx, week, emp.ID)
	if errors.Is(err, store.ErrNotFound) {
		b.send(ctx, m.ChatID, msgNoSchedule, nil)
		return
	}
	if err != nil {
		b.internal(ctx, m.ChatID, "render schedule", err)
		return
	}
	f, err := b.renders.Open(name)
	if err != nil {
		b.internal(ctx, m.ChatID, "open render", err)
		return
	}
	defer func() { _ = f.Close() }()
	caption := fmt.Sprintf(msgScheduleCaption, emp.DisplayName,
		week.Format(dateLayout), week.AddDate(0, 0, 6).Format(dateLayout))
	if err := b.client.SendPhoto(ctx, m.ChatID, render.FileName(l.ZoneName, emp.DisplayName)+".png", f, caption); err != nil {
		b.logger.WarnContext(ctx, "telegram: send photo", "chat_id", m.ChatID, "error", err)
	}
}

// week returns the Monday (a UTC date, as the renders use it) of the
// current or next week by the time zone and cutoff of the settings.
func (b *Bot) week(ctx context.Context, next bool) (time.Time, error) {
	st, err := b.st.Settings(ctx)
	if err != nil {
		return time.Time{}, err
	}
	wk, err := schedule.WeekFor(b.now(), schedule.Rules{Timezone: st.Timezone, WeekCutoff: st.WeekCutoff})
	if err != nil {
		return time.Time{}, err
	}
	y, m, d := wk.Start.Date()
	if next {
		d += 7
	}
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), nil
}

// location is the time zone of the settings, UTC if it cannot be read.
func (b *Bot) location(ctx context.Context) *time.Location {
	st, err := b.st.Settings(ctx)
	if err != nil {
		return time.UTC
	}
	loc, err := time.LoadLocation(st.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// image decides what an image is from who sent it and its caption, before
// downloading anything: an admin's is the weekly schedule unless the caption
// tries to be a product; a linked employee's can only be a product.
func (b *Bot) image(ctx context.Context, m *Message) {
	admin, err := b.st.AdminByTelegramUserID(ctx, m.From.ID)
	if errors.Is(err, store.ErrNotFound) {
		if _, emp, ok := b.linkedEmployee(ctx, m); ok {
			b.skuPhoto(ctx, m, intake.SKUAuthor{EmployeeID: &emp.ID})
		}
		return
	}
	if err != nil {
		b.internal(ctx, m.ChatID, "read admin", err)
		return
	}
	if kind, _, _ := parseCaption(m.Caption); kind != captionOther {
		b.skuPhoto(ctx, m, intake.SKUAuthor{AdminID: &admin.ID})
		return
	}
	if b.albums.ofProduct(ctx, m) {
		b.send(ctx, m.ChatID, msgSKUAlbum, nil)
		return
	}
	b.weekImage(ctx, m, admin.ID)
}

// weekImage takes the weekly image from an admin through the same checks as
// the web upload and answers with the link to its review.
func (b *Bot) weekImage(ctx context.Context, m *Message, adminID int64) {
	if b.uploads == nil {
		b.internal(ctx, m.ChatID, "uploads", errors.New("uploads are not configured"))
		return
	}
	asPhoto := m.Document == nil
	tip := ""
	if asPhoto {
		tip = msgPreferFile
	}
	data, ok := b.fetch(ctx, m, b.perAdmin, msgUploadLimit, tip)
	if !ok {
		return
	}
	up, err := b.uploads.Create(ctx, data, intake.SourceTelegram, adminID)
	var dup *intake.DuplicateError
	var quota *intake.QuotaError
	switch {
	case err == nil:
		b.logger.InfoContext(ctx, "telegram: upload received", "upload_id", up.ID, "admin_id", adminID, "as_photo", asPhoto)
		b.send(ctx, m.ChatID, fmt.Sprintf(msgUploadDone, up.ID, up.WeekStart.Format(dateLayout),
			up.WeekStart.AddDate(0, 0, 6).Format(dateLayout), b.reviewURL(up.ID))+tip, nil)
	case errors.Is(err, intake.ErrType):
		b.send(ctx, m.ChatID, msgUploadType+tip, nil)
	case errors.Is(err, intake.ErrDimensions):
		b.send(ctx, m.ChatID, msgUploadDims, nil)
	case errors.Is(err, intake.ErrTooLarge):
		b.send(ctx, m.ChatID, msgUploadTooLarge+tip, nil)
	case errors.As(err, &dup):
		b.send(ctx, m.ChatID, fmt.Sprintf(msgUploadDup, dup.ID, b.reviewURL(dup.ID)), nil)
	case errors.As(err, &quota):
		b.send(ctx, m.ChatID, msgUploadQuota, nil)
	default:
		b.internal(ctx, m.ChatID, "create upload", err)
	}
}

// fetch downloads the image of m within the size limit and the hourly limit
// of its sender, which is checked before the download but spent only after it
// succeeds: a failed download costs nothing. When ok is false it has already
// answered; tip goes after the size error.
func (b *Bot) fetch(ctx context.Context, m *Message, hourly *limiter, limitText, tip string) (data []byte, ok bool) {
	if hourly.full(m.From.ID) {
		b.send(ctx, m.ChatID, limitText, nil)
		return nil, false
	}
	file := m.Document
	if file == nil {
		file = m.Photo
	}
	if file.Size > intake.MaxBytes {
		b.send(ctx, m.ChatID, msgUploadTooLarge+tip, nil)
		return nil, false
	}
	data, err := b.client.Download(ctx, file.ID, intake.MaxBytes)
	if errors.Is(err, ErrFileTooLarge) {
		b.send(ctx, m.ChatID, msgUploadTooLarge+tip, nil)
		return nil, false
	}
	if err != nil {
		b.logger.WarnContext(ctx, "telegram: download file", "error", err)
		b.send(ctx, m.ChatID, msgUploadFailed, nil)
		return nil, false
	}
	if ok, _ := hourly.allow(m.From.ID); !ok {
		b.send(ctx, m.ChatID, limitText, nil)
		return nil, false
	}
	return data, true
}

// reviewURL is the review page of an upload, built from PUBLIC_URL.
func (b *Bot) reviewURL(uploadID int64) string {
	return b.publicURL + "/admin/revision/" + strconv.FormatInt(uploadID, 10)
}

// internal logs err and tells the user something failed, without details.
func (b *Bot) internal(ctx context.Context, chatID int64, what string, err error) {
	b.logger.ErrorContext(ctx, "telegram: "+what, "error", err)
	b.send(ctx, chatID, msgInternal, nil)
}

func callbackData(act byte, id int64) string {
	return string(rune(act)) + ":" + strconv.FormatInt(id, 10)
}

// parseCallback accepts only "<action>:<positive id>" with a known action
// and a canonical decimal id.
func parseCallback(data string) (byte, int64, bool) {
	if len(data) < 3 || len(data) > maxCallbackData || data[1] != ':' {
		return 0, 0, false
	}
	switch data[0] {
	case actZone, actEmployee, actApprove, actReject:
	default:
		return 0, 0, false
	}
	digits := data[2:]
	if digits[0] == '0' {
		return 0, 0, false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, 0, false
		}
	}
	id, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || id <= 0 {
		return 0, 0, false
	}
	return data[0], id, true
}
