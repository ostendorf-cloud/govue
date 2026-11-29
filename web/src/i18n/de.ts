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
        passwordHint: 'Mindestens {min} Zeichen.',
      },
      login: {
        title: 'Anmelden',
        submit: 'Anmelden',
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
  },
}

export default de
