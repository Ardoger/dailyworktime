package mail

import (
	"bytes"
	"fmt"
	"html/template"
	"time"
)

const (
	// imageName is the Content-ID of the embedded PNG.
	imageName = "horario.png"

	subjectFormat = "Tu horario del %s al %s"
	textFormat    = "Hola %s,\n\nTu horario de la semana del %s al %s está adjunto como imagen " +
		"(horario-%s.png).\n\nSi no quieres recibir estos correos, pide que te quiten del envío por correo.\n"
)

var htmlBody = template.Must(template.New("schedule").Parse(`<!doctype html>
<html lang="es">
<body>
<p>Hola {{.Name}},</p>
<p>Tu horario de la semana del {{.From}} al {{.To}}:</p>
<p><img src="cid:{{.Image}}" alt="Horario de {{.Name}}, semana del {{.From}} al {{.To}}" style="max-width:100%"></p>
<p>También va adjunto como imagen.</p>
<p>Si no quieres recibir estos correos, pide que te quiten del envío por correo.</p>
</body>
</html>
`))

// ScheduleMessage is the weekly e-mail of one person: Spanish subject, text
// and HTML (the name is escaped there), the PNG embedded and attached.
func ScheduleMessage(to, name string, week time.Time, png []byte) (Message, error) {
	from, until := week.Format("02/01/2006"), week.AddDate(0, 0, 6).Format("02/01/2006")
	var h bytes.Buffer
	data := struct{ Name, From, To, Image string }{name, from, until, imageName}
	if err := htmlBody.Execute(&h, data); err != nil {
		return Message{}, fmt.Errorf("mail: render body: %w", err)
	}
	return Message{
		To:         to,
		ToName:     name,
		Subject:    fmt.Sprintf(subjectFormat, from, until),
		Text:       fmt.Sprintf(textFormat, name, from, until, week.Format(time.DateOnly)),
		HTML:       h.String(),
		ImageName:  imageName,
		AttachName: "horario-" + week.Format(time.DateOnly) + ".png",
		Image:      png,
	}, nil
}
