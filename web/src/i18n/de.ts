// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import type { MessageTree } from './messages'

/** govue's own visitor-facing strings, German. Every key lives under govue. */
const de: MessageTree = {
  govue: {
    skipLink: 'Zum Inhalt springen',
    button: {
      loading: 'Wird ausgeführt',
    },
    confirm: {
      confirm: 'Löschen',
      cancel: 'Abbrechen',
    },
    empty: {
      title: 'Noch nichts vorhanden',
      description: 'Hier gibt es noch keine Einträge.',
    },
    error: {
      title: 'Etwas ist schiefgegangen',
      message: 'Die Anfrage ist fehlgeschlagen. Bitte erneut versuchen.',
      retry: 'Erneut versuchen',
      requestId: 'Anfrage-ID',
    },
    field: {
      required: '(Pflichtfeld)',
    },
    fileInput: {
      accepted: 'Erlaubt: {types}.',
      maxSize: 'Maximale Größe: {size}.',
      wrongType: 'Dieser Dateityp ist nicht erlaubt.',
      tooLarge: 'Die Datei ist zu groß. Die maximale Größe ist {size}.',
    },
    footer: {
      label: 'Fußbereich',
    },
    nav: {
      label: 'Hauptmenü',
      menu: 'Menü',
    },
    toast: {
      success: 'Erfolg',
      info: 'Hinweis',
      error: 'Fehler',
      dismiss: 'Schließen',
    },
    theme: {
      label: 'Darstellung',
      system: 'System',
      light: 'Hell',
      dark: 'Dunkel',
      compact: {
        system: 'Dem System folgen',
        light: 'Heller Modus',
        dark: 'Dunkler Modus',
      },
      cycle: '{label}: {current}. Als Nächstes: {next}',
    },
    language: {
      label: 'Sprache',
    },
    passkey: {
      login: { label: 'Mit Passkey anmelden' },
      enrol: { label: 'Passkey hinzufügen' },
      second: { label: 'Passkey verwenden' },
      busy: 'Warte auf deinen Passkey',
      cancelled: 'Die Passkey-Abfrage wurde geschlossen. Es hat sich nichts geändert.',
      error: {
        reauthentication_required: 'Bitte melde dich erneut an und versuche es noch einmal.',
        invalid_passkey: 'Der Passkey konnte nicht hinzugefügt werden. Bitte versuche es erneut.',
        invalid_credentials: 'Der Passkey konnte nicht geprüft werden.',
        last_factor:
          'Das ist deine letzte Möglichkeit zur Anmeldung, sie kann nicht entfernt werden.',
        not_found: 'Dieser Passkey existiert nicht mehr.',
        unsupported: 'Dieser Browser unterstützt keine Passkeys.',
        unauthenticated: 'Du bist nicht angemeldet. Bitte melde dich an und versuche es erneut.',
        invalid_argument:
          'Die Anfrage war nicht gültig. Bitte prüfe deine Eingabe und versuche es erneut.',
        permission_denied:
          'Die Anfrage wurde abgelehnt. Bitte lade die Seite neu und versuche es erneut.',
        rate_limited: 'Zu viele Versuche. Bitte warte einen Moment und versuche es erneut.',
        unavailable: 'Der Server ist ausgelastet. Bitte versuche es gleich noch einmal.',
        network: 'Keine Verbindung zum Server. Bitte prüfe dein Netzwerk und versuche es erneut.',
        already_registered: 'Dieses Gerät hat bereits einen Passkey für dein Konto.',
        busy: 'Eine andere Passkey-Abfrage ist offen.',
        bearer_unsupported: 'Passkeys sind in dieser App nicht verfügbar.',
        failed: 'Etwas ist schiefgegangen. Bitte versuche es erneut.',
      },
    },
    legal: {
      link: {
        imprint: 'Impressum',
        privacy: 'Datenschutz',
        terms: 'AGB',
        agreement: 'Vereinbarung',
      },
      title: {
        imprint: 'Impressum',
        privacy: 'Datenschutzerklärung',
        terms: 'Allgemeine Geschäftsbedingungen',
        agreement: 'Vereinbarung',
      },
      back: 'Zurück zur Startseite',
    },
    agreement: {
      parties: 'Parteien',
      notes: 'Offene Hinweise',
    },
    account: {
      field: {
        login: 'Login',
        password: 'Passwort',
        code: 'Code aus deiner Authenticator-App',
        codeHint: 'Sechs Ziffern. Ein Code gilt nur einmal.',
        recoveryCode: 'Wiederherstellungscode',
        recoveryCodeHint: 'Einer der Codes, die du gespeichert hast. Ein Code gilt nur einmal.',
        passwordHint: 'Mindestens {min} Zeichen.',
        currentPassword: 'Aktuelles Passwort',
        newPassword: 'Neues Passwort',
        newEmail: 'Neue E-Mail-Adresse',
      },
      page: {
        title: 'Konto',
        loading: 'Das Konto wird geladen',
        noPassword:
          'Dieses Konto meldet sich über einen Anbieter an und hat kein Passwort. Passwort, E-Mail-Adresse und Löschung sind hier nicht verfügbar.',
        noPasswordNeutral:
          'Dieses Konto hat kein Passwort. Passwort, E-Mail-Adresse und Löschung sind hier nicht verfügbar.',
      },
      password: {
        title: 'Passwort ändern',
        intro: 'Mit der Änderung enden alle Sitzungen, auch diese.',
        submit: 'Passwort ändern',
        done: 'Dein Passwort wurde geändert. Alle Sitzungen sind beendet. Bitte melde dich erneut an.',
        doneSessionsLeft:
          'Dein Passwort wurde geändert, aber nicht alle Sitzungen konnten beendet werden. Ändere das Passwort noch einmal, um die übrigen zu beenden.',
      },
      email: {
        title: 'E-Mail-Adresse ändern',
        intro:
          'Die Adresse ist der Login. Ein Link an die neue Adresse bestätigt die Änderung. Bis dahin bleibt die alte Adresse der Login.',
        submit: 'Bestätigungslink senden',
        sent: 'Wenn die Adresse verwendet werden kann, ist ein Link unterwegs. Er gilt eine Stunde.',
      },
      oidc: {
        title: 'Anmeldeanbieter',
        linked: 'Dieses Konto ist mit dem Anbieter verknüpft.',
        unlinked: 'Dieses Konto ist noch nicht mit dem Anbieter verknüpft.',
        link: 'Anbieter verknüpfen',
        done: 'Der Anbieter ist verknüpft.',
        failed: 'Das Verknüpfen des Anbieters ist fehlgeschlagen. Es wurde nichts geändert.',
        listLabel: 'Verknüpfte Anmeldeanbieter',
        identityFallback: 'Verknüpfte Identität',
        unlink: 'Trennen',
        unlinkNamed: '{name} trennen',
        unlinkHint: 'Wird zum Trennen eines Anbieters gebraucht.',
        unlinkNeedsPassword:
          'Ein Anbieter lässt sich nur mit einem Passwort trennen. Dieses Konto hat keins.',
        unlinkDone: 'Der Anbieter ist getrennt.',
        dialogTitle: 'Diesen Anbieter trennen?',
        dialogMessage:
          'Du kannst dich danach nicht mehr damit anmelden. Du kannst ihn später wieder verknüpfen, solange du angemeldet bist.',
        unlinkConfirm: 'Trennen',
        lastMethod:
          'Das ist die einzige Möglichkeit, dich bei diesem Konto anzumelden. Sie lässt sich nicht trennen.',
        gone: 'Dieser Anbieter ist nicht mehr verknüpft. Die Liste wurde aktualisiert.',
        unlinkRefused:
          'Die Anfrage wurde abgelehnt. Bitte lade die Seite neu und versuche es erneut.',
      },
      delete: {
        title: 'Konto löschen',
        intro:
          'Das Konto wird nach einer Frist entfernt. Bis dahin bricht ein Link in einer Mail die Löschung ab.',
        submit: 'Konto löschen',
        dialogTitle: 'Dieses Konto löschen?',
        dialogMessage:
          'Alle Sitzungen enden jetzt. Nach {period} werden das Konto und seine Daten endgültig entfernt. Bis dahin bricht ein Link in einer Mail die Löschung ab.',
        subject: 'Dieses Konto',
        confirm: 'Konto löschen',
        period: {
          one: 'einem Tag',
          many: '{n} Tagen',
        },
        queued:
          'Das Konto ist zur Löschung vorgemerkt und wird am {due} entfernt. Alle Sitzungen sind beendet. Ein Link in der Benachrichtigung per Mail bricht die Löschung ab.',
        queuedNoDate:
          'Das Konto ist zur Löschung vorgemerkt. Alle Sitzungen sind beendet. Ein Link in der Benachrichtigung per Mail bricht die Löschung bis zum Ende der Frist ab.',
      },
      link: {
        missing:
          'Dieser Link ist unvollständig. Er muss genau so geöffnet werden, wie er in der Mail stand.',
      },
      emailConfirm: {
        title: 'E-Mail-Adresse bestätigen',
        intro:
          'Mit der Bestätigung wird die neue Adresse zum Login. Eine Anmeldung ist nicht nötig.',
        button: 'Adresse bestätigen',
        done: 'Die Adresse ist bestätigt und jetzt der Login. Bitte melde dich damit an.',
      },
      deleteRevoke: {
        title: 'Kontolöschung abbrechen',
        intro: 'Dieser Button bricht die Löschung des Kontos ab. Eine Anmeldung ist nicht nötig.',
        button: 'Löschung abbrechen',
        done: 'Die Löschung ist abgebrochen. Alle Sitzungen sind beendet, daher ist eine neue Anmeldung nötig.',
        sessionsLeft:
          'Das Beenden der Sitzungen ist fehlgeschlagen. Eine Passwortänderung nach der Anmeldung beendet jede übrige Sitzung.',
      },
      login: {
        title: 'Anmelden',
        submit: 'Anmelden',
        continue: 'Weiter',
        secondTitle: 'Zweiter Schritt',
        secondIntro: 'Das Passwort ist korrekt. Ein weiterer Schritt schließt die Anmeldung ab.',
        secondRefused:
          'Der Code oder der Passkey ist nicht korrekt, oder die Anmeldung ist abgelaufen. Bei weiteren Fehlschlägen hilft ein Neustart.',
        recoveryTitle: 'Mit Wiederherstellungscode anmelden',
        recoveryUse: 'Wiederherstellungscode verwenden',
        totpUse: 'Authenticator-App verwenden',
        restart: 'Neu beginnen',
        noSecondFactor:
          'Dieses Konto hat keinen zweiten Schritt eingerichtet, daher reicht das Passwort allein nicht zur Anmeldung. Zuerst muss einer eingerichtet werden.',
      },
      recovery: {
        title: 'Wiederherstellungscodes',
        intro:
          'Mit Wiederherstellungscodes meldest du dich an, wenn du deine Authenticator-App und alle Passkeys verloren hast. Ein neuer Satz ersetzt alle früheren Codes.',
        left: 'Verbleibende Codes: {n}',
        submit: 'Neue Codes erstellen',
        shownIntro:
          'Speichere diese Codes jetzt, zum Beispiel in einem Passwortmanager. Sie werden nur einmal angezeigt, und jeder gilt nur einmal.',
        listLabel: 'Wiederherstellungscodes',
        saved: 'Ich habe die Codes gespeichert',
        hidden: 'Die Codes sind ausgeblendet. Erst ein neuer Satz zeigt wieder Codes an.',
        unavailable: 'Wiederherstellungscodes sind hier nicht verfügbar.',
      },
      signup: {
        title: 'Konto erstellen',
        submit: 'Konto erstellen',
      },
      totp: {
        title: 'Authenticator-App einrichten',
        intro:
          'Füge dieses Konto mit dem Geheimnis oder dem Link unten in eine Authenticator-App ein und gib dann den Code ein, den die App anzeigt.',
        secret: 'Geheimnis',
        uri: 'Einrichtungslink',
        openApp: 'In Authenticator-App öffnen',
        submit: 'Code bestätigen',
        lost: 'Dieses Geheimnis wird nur einmal angezeigt. Bewahre es auf, bis du einen Code bestätigt hast.',
      },
      error: {
        required: 'Bitte fülle dieses Feld aus.',
        invalidCredentials: 'Login, Passwort oder Code sind nicht korrekt.',
        busy: 'Der Server ist ausgelastet. Bitte versuche es gleich noch einmal.',
        rateLimited: 'Zu viele Versuche. Bitte warte einen Moment und versuche es erneut.',
        taken: 'Dieser Login ist bereits vergeben.',
        loginInvalid: 'Dieser Login ist nicht gültig.',
        passwordTooShort: 'Das Passwort braucht mindestens {min} Zeichen.',
        passwordTooLong: 'Das Passwort ist zu lang.',
        crossOrigin:
          'Die Anfrage wurde abgelehnt. Bitte lade die Seite neu und versuche es erneut.',
        signupRefused:
          'Die Registrierung ist nicht offen, oder die Anfrage wurde abgelehnt. Bitte lade die Seite neu und versuche es erneut.',
        network: 'Keine Verbindung zum Server. Bitte prüfe dein Netzwerk und versuche es erneut.',
        generic: 'Etwas ist schiefgegangen. Bitte versuche es erneut.',
        wrongPassword: 'Das aktuelle Passwort ist nicht korrekt.',
        tokenInvalid:
          'Dieser Link ist nicht mehr gültig. Er ist abgelaufen oder wurde schon benutzt.',
        linkUsedUp:
          'Die Änderung ist möglicherweise nicht durchgegangen, und dieser Link ist verbraucht. Ein neuer Link muss angefordert werden.',
        stale:
          'Das Konto hat sich während der Anfrage geändert. Es wurde nichts geändert. Bitte versuche es erneut.',
        passwordUnknown:
          'Die Änderung ist möglicherweise nicht durchgegangen. Bitte melde dich mit dem neuen Passwort an, um das herauszufinden.',
        sessionEnded:
          'Deine Sitzung ist beendet. Bitte melde dich erneut an und versuche es noch einmal.',
        rateLimitedWait: 'Zu viele Versuche. Bitte versuche es {wait} erneut.',
        passwordInvalid: 'Dieses Passwort kann nicht verwendet werden.',
        emailInvalid: 'Diese E-Mail-Adresse ist nicht gültig.',
      },
    },
    contact: {
      title: 'Kontakt',
      field: {
        name: 'Name',
        email: 'E-Mail-Adresse',
        message: 'Nachricht',
        honeypot: 'Dieses Feld bitte leer lassen',
      },
      wait: {
        minute: 'in etwa einer Minute',
        minutes: 'in etwa {n} Minuten',
        hour: 'in etwa einer Stunde',
        hours: 'in etwa {n} Stunden',
      },
      privacy: 'Datenschutzerklärung',
      privacyIntro: 'So gehen wir mit deinen Angaben um:',
      submit: 'Nachricht senden',
      sending: 'Deine Nachricht wird gesendet',
      success: 'Danke. Deine Nachricht wurde gesendet.',
      another: 'Weitere Nachricht schreiben',
      failure: 'Das Senden ist fehlgeschlagen.',
      unavailable: 'Das Kontaktformular ist nicht verfügbar.',
      error: {
        required: 'Bitte fülle dieses Feld aus.',
        tooLong: 'Das ist zu lang. Erlaubt sind höchstens {max} Zeichen.',
        invalidChars: 'Das enthält Zeichen, die nicht erlaubt sind.',
        nonAsciiEmail:
          'Bitte nutze eine E-Mail-Adresse ohne Umlaute und andere Sonderzeichen, etwa ä, ö, ü, ß oder é.',
        invalid: 'Das ist nicht gültig.',
        consentRequired: 'Bitte stimme zu, bevor du sendest.',
        invalidRequest:
          'Das Formular konnte nicht angenommen werden. Bitte prüfe deine Eingaben und versuche es erneut.',
        notConfigured:
          'Das Kontaktformular ist noch nicht eingerichtet. Bitte versuche es später erneut.',
        powRequired:
          'Die Spam-Prüfung fehlt. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powInvalid:
          'Die Spam-Prüfung ist fehlgeschlagen. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powExpired:
          'Die Spam-Prüfung ist abgelaufen. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powTooFast:
          'Das Formular wurde zu schnell gesendet. Bitte warte einen Moment und sende es erneut.',
        powReplay:
          'Die Spam-Prüfung wurde schon verwendet. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powBusy:
          'Der Server ist gerade ausgelastet. Es wurde nichts gesendet. Bitte versuche es gleich erneut.',
        powBusyWait:
          'Der Server ist gerade ausgelastet. Es wurde nichts gesendet. Bitte versuche es {wait} erneut.',
        mailLimit:
          'Das Formular hat sein Limit an Nachrichten vorerst erreicht. Es wurde nichts gesendet. Bitte versuche es später erneut.',
        mailLimitWait:
          'Das Formular hat sein Limit an Nachrichten vorerst erreicht. Es wurde nichts gesendet. Bitte versuche es {wait} erneut.',
        sendFailed:
          'Deine Nachricht wurde möglicherweise nicht gesendet. Bitte prüfe das, bevor du sie erneut sendest, oder schreibe auf einem anderen Weg.',
        rateLimited: 'Zu viele Nachrichten. Bitte warte ein paar Minuten und versuche es erneut.',
        rateLimitedWait: 'Zu viele Nachrichten. Bitte versuche es {wait} erneut.',
        tooLarge: 'Die Nachricht ist zu groß zum Senden.',
        refused: 'Die Anfrage wurde abgelehnt. Bitte lade die Seite neu und versuche es erneut.',
        solver:
          'Die Spam-Prüfung konnte in diesem Browser nicht laufen. Es wurde nichts gesendet. Bitte lade die Seite neu oder nutze einen anderen Browser.',
        network: 'Keine Verbindung zum Server. Bitte prüfe dein Netzwerk und versuche es erneut.',
        generic: 'Etwas ist schiefgegangen. Bitte versuche es erneut.',
      },
    },
    waitlist: {
      title: 'Warteliste',
      field: {
        email: 'E-Mail-Adresse',
        honeypot: 'Dieses Feld bitte leer lassen',
      },
      privacy: 'Datenschutzerklärung',
      privacyIntro: 'So gehen wir mit deinen Angaben um:',
      submit: 'Auf die Warteliste',
      solving: 'Die Spam-Prüfung läuft in deinem Browser. Das dauert ein paar Sekunden.',
      sending: 'Deine Anfrage wird gesendet',
      success:
        'Fast geschafft. Bitte sieh in dein Postfach und bestätige deine Adresse über den Link in der Mail. Eine Adresse, die schon auf der Liste steht, bekommt keine neue Mail.',
      another: 'Andere Adresse eintragen',
      failure: 'Die Anfrage ist fehlgeschlagen.',
      unavailable: 'Das Formular der Warteliste ist nicht verfügbar.',
      noscript:
        'Dieses Formular braucht JavaScript, weil es eine Spam-Prüfung in deinem Browser ausführt. Bitte schalte JavaScript ein, um dich auf die Warteliste zu setzen.',
      unsupported:
        'Dieser Browser kann die Spam-Prüfung dieses Formulars nicht ausführen. Bitte nutze einen aktuellen Browser, um dich auf die Warteliste zu setzen.',
      error: {
        required: 'Bitte gib deine E-Mail-Adresse ein.',
        tooLong: 'Das ist zu lang. Erlaubt sind höchstens {max} Zeichen.',
        invalidChars: 'Das enthält Zeichen, die nicht erlaubt sind.',
        nonAsciiEmail:
          'Bitte nutze eine E-Mail-Adresse ohne Umlaute und andere Sonderzeichen, etwa ä, ö, ü, ß oder é.',
        invalid: 'Das ist keine gültige E-Mail-Adresse.',
        consentRequired: 'Bitte stimme zu, bevor du dich einträgst.',
        invalidRequest:
          'Das Formular konnte nicht angenommen werden. Bitte prüfe deine Eingaben und versuche es erneut.',
        notConfigured:
          'Die Warteliste ist noch nicht eingerichtet. Bitte versuche es später erneut.',
        powRequired:
          'Die Spam-Prüfung fehlt. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powInvalid:
          'Die Spam-Prüfung ist fehlgeschlagen. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powExpired:
          'Die Spam-Prüfung ist abgelaufen. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powTooFast:
          'Das Formular wurde zu schnell gesendet. Bitte warte einen Moment und sende es erneut.',
        powReplay:
          'Die Spam-Prüfung wurde schon verwendet. Es wurde nichts gesendet. Bitte sende das Formular erneut.',
        powBusy:
          'Der Server ist gerade ausgelastet. Es wurde nichts gesendet. Bitte versuche es gleich erneut.',
        powBusyWait:
          'Der Server ist gerade ausgelastet. Es wurde nichts gesendet. Bitte versuche es {wait} erneut.',
        mailLimit:
          'Die Warteliste hat ihr Limit an Mails vorerst erreicht. Es wurde nichts gesendet. Bitte versuche es später erneut.',
        mailLimitWait:
          'Die Warteliste hat ihr Limit an Mails vorerst erreicht. Es wurde nichts gesendet. Bitte versuche es {wait} erneut.',
        rateLimited: 'Zu viele Anfragen. Bitte warte ein paar Minuten und versuche es erneut.',
        rateLimitedWait: 'Zu viele Anfragen. Bitte versuche es {wait} erneut.',
        tooLarge: 'Die Anfrage ist zu groß zum Senden.',
        refused: 'Die Anfrage wurde abgelehnt. Bitte lade die Seite neu und versuche es erneut.',
        solver:
          'Die Spam-Prüfung konnte in diesem Browser nicht laufen. Es wurde nichts gesendet. Bitte lade die Seite neu oder nutze einen anderen Browser.',
        network: 'Keine Verbindung zum Server. Bitte prüfe dein Netzwerk und versuche es erneut.',
        generic: 'Etwas ist schiefgegangen. Bitte versuche es erneut.',
      },
    },
    mcp: {
      title: 'MCP-Zugang',
      intro:
        'Verbinde einen KI-Client über MCP mit deinem Konto. Ein Token handelt als du, halte es also geheim.',
      endpoint: {
        label: 'Endpunkt',
        copy: 'Endpunkt kopieren',
        copied: 'Endpunkt kopiert',
      },
      tools: {
        title: 'Werkzeuge',
      },
      scopes: {
        title: 'Berechtigungen',
      },
      tokens: {
        title: 'Tokens',
        empty: 'Noch kein Token.',
        created: 'Erstellt am {date}',
        expires: 'Läuft ab am {date}',
        status: {
          active: 'Aktiv',
          expired: 'Abgelaufen',
          revoked: 'Widerrufen',
        },
      },
      mint: {
        title: 'Token erstellen',
        name: 'Name',
        scope: 'Berechtigung',
        lifetime: 'Gültigkeit',
        days: {
          one: '1 Tag',
          many: '{n} Tage',
        },
        submit: 'Token erstellen',
        busy: 'Das Token wird erstellt',
        limit:
          'Du hast das Limit von {n} Tokens erreicht. Widerrufe eines, um ein weiteres zu erstellen.',
      },
      secret: {
        title: 'Dein neues Token',
        warning:
          'Kopiere es jetzt. Es wird nur einmal angezeigt und lässt sich nicht erneut abrufen.',
        copy: 'Token kopieren',
        copied: 'Token kopiert',
        done: 'Ich habe es kopiert',
      },
      copyFailed: 'Das Kopieren ist fehlgeschlagen. Markiere den Text und kopiere ihn von Hand.',
      revoke: {
        submit: 'Widerrufen',
        dialogTitle: 'Dieses Token widerrufen?',
        dialogMessage:
          'Clients, die {name} nutzen, funktionieren sofort nicht mehr. Das lässt sich nicht rückgängig machen.',
        confirm: 'Token widerrufen',
        busy: 'Das Token wird widerrufen',
      },
      connect: {
        title: 'Client verbinden',
        intro:
          'Füge diesen Block der Client-Konfiguration hinzu und ersetze den Platzhalter durch dein Token.',
        client: 'Client',
        envHint:
          'Dieser Block liest das Token aus der Umgebungsvariable {name}. Setze sie auf dein Token.',
        copy: 'Konfiguration kopieren',
        copied: 'Konfiguration kopiert',
      },
      problem: {
        failed: 'Die Anfrage ist fehlgeschlagen. Versuche es erneut.',
        rateLimited: 'Zu viele Anfragen. Warte einen Moment und versuche es erneut.',
        tokenLimit:
          'Das Token wurde nicht erstellt. Du hast {n} Tokens, die nicht widerrufen sind, abgelaufene eingeschlossen. Widerrufe eines und versuche es erneut.',
      },
    },
  },
}

export default de
