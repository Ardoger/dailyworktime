package telegram

// Texts the bot sends (UI text in Spanish). Plain text: no parse mode, so a
// name read from an image or a Telegram profile is never interpreted.
const (
	msgHelp = "Hola. Con este bot recibes tu horario semanal.\n\n" +
		"/vincular: elige tu zona y tu nombre; un administrador aprueba la solicitud.\n" +
		"/horario: tu horario de esta semana.\n" +
		"/siguiente: tu horario de la semana siguiente.\n" +
		"/desvincular: quita la vinculación de tu cuenta."

	msgHelpAdmin = "\n\nComo administrador: envía la imagen semanal y te respondo con el enlace a su revisión " +
		"(mejor como archivo que como foto). Las solicitudes de vinculación te llegan con botones Aprobar y Rechazar."

	msgUnknown         = "No entendí ese mensaje. Escribe /start para ver los comandos."
	msgSlowDown        = "Demasiados mensajes seguidos. Espera un minuto y vuelve a intentarlo."
	msgInternal        = "Algo falló de nuestro lado. Inténtalo más tarde."
	msgBadButton       = "Ese botón ya no es válido. Empieza de nuevo con /vincular."
	msgPickZone        = "¿En qué zona trabajas?"
	msgPickName        = "¿Cuál es tu nombre?"
	msgNoZones         = "Todavía no hay zonas dadas de alta. Pide ayuda a un administrador."
	msgNoNames         = "No hay nombres disponibles en esa zona. Si el tuyo falta, pide ayuda a un administrador."
	msgNameTaken       = "Ese nombre ya no está disponible. Empieza de nuevo con /vincular."
	msgRequestSent     = "Listo: tu solicitud para vincularte como %s (%s) quedó pendiente. Te aviso cuando un administrador la revise; vence en 7 días."
	msgLinkPending     = "Ya tienes una solicitud pendiente como %s (%s). Espera a que un administrador la revise o cancélala con /desvincular."
	msgLinkApproved    = "Ya estás vinculado como %s (%s). Usa /desvincular si necesitas cambiarlo."
	msgNotLinked       = "Primero vincula tu cuenta con /vincular; un administrador debe aprobarla."
	msgUnlinked        = "Listo: se quitó tu vinculación como %s."
	msgNothingToUnlink = "No tienes una vinculación activa."
	msgNoSchedule      = "Todavía no hay un horario publicado para esa semana."
	msgScheduleCaption = "%s · semana del %s al %s"

	// Admin side.
	msgLinkRequest   = "Solicitud de vinculación #%d\nTelegram: %s (id %d)\nColaborador: %s (%s)\nVence: %s"
	msgApprove       = "Aprobar"
	msgReject        = "Rechazar"
	msgNotAllowed    = "No tienes permiso para esta acción."
	msgLinkGone      = "La solicitud ya no existe."
	msgLinkDecided   = "La solicitud ya fue resuelta."
	msgLinkExpired   = "La solicitud venció: la persona debe pedirla de nuevo."
	msgEmployeeTaken = "Ese colaborador ya tiene otra cuenta vinculada."
	msgApproved      = "Aprobada"
	msgRejected      = "Rechazada"
	msgDecidedAdmin  = "Solicitud #%d %s: %s (%s)."
	msgLinkOK        = "Tu vinculación como %s fue aprobada. Usa /horario para ver tu horario."
	msgLinkNo        = "Tu solicitud de vinculación como %s fue rechazada. Si es un error, habla con un administrador."
	msgLinkEnded     = "Un administrador quitó tu vinculación como %s. Ya no recibirás tu horario aquí; pide /vincular si fue un error."

	// Uploads.
	msgImageNotAdmin  = "Solo un administrador puede enviar la imagen del horario."
	msgUploadLimit    = "Llegaste al máximo de imágenes por hora. Intenta más tarde."
	msgUploadTooLarge = "La imagen supera el máximo de 10 MB."
	msgUploadType     = "El archivo debe ser una imagen PNG, JPEG o WebP."
	msgUploadDims     = "La imagen supera el máximo de 8000 × 8000 píxeles."
	msgUploadDup      = "Esta imagen ya se subió (subida #%d): %s"
	msgUploadQuota    = "Se alcanzó el tope diario de extracciones; intenta mañana."
	msgUploadFailed   = "No pude descargar la imagen. Inténtalo de nuevo."
	msgUploadDone     = "Recibí la imagen (subida #%d, semana del %s al %s). Revísala aquí:\n%s"
	msgPreferFile     = "\n\nConsejo: la próxima vez envíala como archivo; como foto, Telegram la comprime y se lee peor."
)
