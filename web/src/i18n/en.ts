// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import type { MessageTree } from './messages'

/** govue's own visitor-facing strings, English. Every key lives under govue. */
const en: MessageTree = {
  govue: {
    skipLink: 'Skip to content',
    button: {
      loading: 'Working',
    },
    confirm: {
      confirm: 'Delete',
      cancel: 'Cancel',
    },
    empty: {
      title: 'Nothing here yet',
      description: 'There are no entries to show.',
    },
    error: {
      title: 'Something went wrong',
      message: 'The request failed. Please try again.',
      retry: 'Try again',
      requestId: 'Request id',
    },
    field: {
      required: '(required)',
    },
    fileInput: {
      accepted: 'Accepted: {types}.',
      maxSize: 'Maximum size: {size}.',
      wrongType: 'This file type is not accepted.',
      tooLarge: 'This file is too large. The maximum size is {size}.',
    },
    footer: {
      label: 'Footer',
    },
    nav: {
      label: 'Main',
      menu: 'Menu',
    },
    toast: {
      success: 'Success',
      info: 'Info',
      error: 'Error',
      dismiss: 'Dismiss',
    },
    theme: {
      label: 'Theme',
      system: 'System',
      light: 'Light',
      dark: 'Dark',
      compact: {
        system: 'Follow the system',
        light: 'Light mode',
        dark: 'Dark mode',
      },
      // The name of the cycle button: the group label, the current mode and
      // the one a press moves to, each a compact name.
      cycle: '{label}: {current}. Next: {next}',
    },
    language: {
      label: 'Language',
    },
    passkey: {
      login: { label: 'Log in with a passkey' },
      enrol: { label: 'Add a passkey' },
      second: { label: 'Use a passkey' },
      busy: 'Waiting for your passkey',
      cancelled: 'The passkey prompt was closed. Nothing changed.',
      error: {
        reauthentication_required: 'Please log in again, then try once more.',
        invalid_passkey: 'The passkey could not be added. Please try again.',
        invalid_credentials: 'The passkey could not be verified.',
        last_factor: 'This is your last way to log in, so it cannot be removed.',
        not_found: 'This passkey no longer exists.',
        unsupported: 'This browser does not support passkeys.',
        unauthenticated: 'You are not logged in. Please log in and try again.',
        invalid_argument: 'The request was not valid. Please check your input and try again.',
        permission_denied: 'The request was refused. Please reload the page and try again.',
        rate_limited: 'Too many attempts. Please wait a moment and try again.',
        unavailable: 'The server is busy. Please try again in a moment.',
        network: 'No connection to the server. Please check your network and try again.',
        already_registered: 'This device already has a passkey for your account.',
        busy: 'Another passkey prompt is open.',
        bearer_unsupported: 'Passkeys are not available in this app.',
        failed: 'Something went wrong. Please try again.',
      },
    },
    legal: {
      link: {
        imprint: 'Imprint',
        privacy: 'Privacy',
        terms: 'Terms',
        agreement: 'Agreement',
      },
      title: {
        imprint: 'Imprint',
        privacy: 'Privacy policy',
        terms: 'Terms and conditions',
        agreement: 'Agreement',
      },
      back: 'Back to the start page',
    },
    agreement: {
      parties: 'Parties',
      notes: 'Open notes',
    },
    account: {
      field: {
        login: 'Login',
        password: 'Password',
        code: 'Code from your authenticator app',
        codeHint: 'Six digits. A code works once.',
        recoveryCode: 'Recovery code',
        recoveryCodeHint: 'One of the codes you saved. A code works once.',
        passwordHint: 'At least {min} characters.',
        currentPassword: 'Current password',
        newPassword: 'New password',
        newEmail: 'New email address',
      },
      page: {
        title: 'Account',
        loading: 'Loading the account',
        noPassword:
          'This account signs in through a provider and has no password. Password, email address and deletion are not available here.',
        noPasswordNeutral:
          'This account has no password. Password, email address and deletion are not available here.',
      },
      password: {
        title: 'Change password',
        intro: 'Every session ends with the change, this one too.',
        submit: 'Change password',
        done: 'Your password is changed. Every session has ended. Please log in again.',
        doneSessionsLeft:
          'Your password is changed, but not every session could be ended. Change the password once more to end the rest.',
      },
      email: {
        title: 'Change email address',
        intro:
          'The address is the login. A link to the new address confirms the change. The old address stays the login until then.',
        submit: 'Send confirmation link',
        sent: 'If the address can be used, a link is on its way. It works for one hour.',
      },
      oidc: {
        title: 'Sign-in provider',
        linked: 'This account is linked to the provider.',
        unlinked: 'This account is not linked to the provider yet.',
        link: 'Link provider',
        done: 'The provider is linked.',
        failed: 'Linking the provider failed. Nothing was changed.',
        listLabel: 'Linked sign-in providers',
        identityFallback: 'Linked identity',
        unlink: 'Unlink',
        unlinkNamed: 'Unlink {name}',
        unlinkHint: 'Needed to unlink a provider.',
        unlinkNeedsPassword:
          'A provider can only be unlinked with a password. This account has none.',
        unlinkDone: 'The provider is unlinked.',
        dialogTitle: 'Unlink this provider?',
        dialogMessage:
          'You can no longer sign in with it. You can link it again later while you are signed in.',
        unlinkConfirm: 'Unlink',
        lastMethod: 'This is the only way to sign in to this account, so it cannot be unlinked.',
        gone: 'This provider is not linked any more. The list was updated.',
        unlinkRefused: 'The request was refused. Please reload the page and try again.',
      },
      delete: {
        title: 'Delete account',
        intro:
          'The account is removed after a grace period. A link in a mail cancels the deletion until then.',
        submit: 'Delete account',
        dialogTitle: 'Delete this account?',
        dialogMessage:
          'All sessions end now. After {period} the account and its data are removed for good. Until then a link in a mail cancels the deletion.',
        subject: 'This account',
        confirm: 'Delete account',
        period: {
          one: 'one day',
          many: '{n} days',
        },
        queued:
          'The account is queued for deletion and will be removed on {due}. All sessions have ended. A link in the notice mail cancels the deletion.',
        queuedNoDate:
          'The account is queued for deletion. All sessions have ended. A link in the notice mail cancels the deletion until the grace period is over.',
      },
      link: {
        missing: 'This link is incomplete. It has to be opened exactly as it came in the mail.',
      },
      emailConfirm: {
        title: 'Confirm email address',
        intro: 'Confirming makes the new address the login. No login is needed.',
        button: 'Confirm address',
        done: 'The address is confirmed and is the login now. Please log in with it.',
      },
      deleteRevoke: {
        title: 'Cancel account deletion',
        intro: 'This button cancels the deletion of the account. No login is needed.',
        button: 'Cancel deletion',
        done: 'The deletion is cancelled. All sessions have ended, so a new login is needed.',
        sessionsLeft:
          'Ending the sessions failed. A password change after the login ends every session that is left.',
      },
      login: {
        title: 'Log in',
        submit: 'Log in',
        continue: 'Continue',
        secondTitle: 'Second step',
        secondIntro: 'Your password is correct. One more step finishes the login.',
        secondRefused:
          'The code or the passkey is not correct, or the login has timed out. Start over if it keeps failing.',
        recoveryTitle: 'Log in with a recovery code',
        recoveryUse: 'Use a recovery code',
        totpUse: 'Use the authenticator app',
        restart: 'Start over',
        noSecondFactor:
          'This account has no second step set up, so the password alone cannot log in. Set one up first.',
      },
      recovery: {
        title: 'Recovery codes',
        intro:
          'Recovery codes let you log in when you have lost your authenticator app and every passkey. A new set replaces all earlier codes.',
        left: 'Codes left: {n}',
        submit: 'Create new codes',
        shownIntro:
          'Save these codes now, for example in a password manager. They are shown only once, and each one works once.',
        listLabel: 'Recovery codes',
        saved: 'I have saved the codes',
        hidden: 'The codes are hidden. Only a new set shows codes again.',
        unavailable: 'Recovery codes are not available here.',
      },
      signup: {
        title: 'Create an account',
        submit: 'Create account',
      },
      totp: {
        title: 'Set up your authenticator app',
        intro:
          'Add this account to an authenticator app with the secret or the link below, then enter the code the app shows.',
        secret: 'Secret',
        uri: 'Provisioning link',
        openApp: 'Open in authenticator app',
        submit: 'Confirm code',
        lost: 'This secret is shown only once. Keep it until you have confirmed a code.',
      },
      error: {
        required: 'Please fill in this field.',
        invalidCredentials: 'The login, the password or the code is not correct.',
        busy: 'The server is busy. Please try again in a moment.',
        rateLimited: 'Too many attempts. Please wait a moment and try again.',
        taken: 'This login is already taken.',
        loginInvalid: 'This login is not valid.',
        passwordTooShort: 'The password needs at least {min} characters.',
        passwordTooLong: 'The password is too long.',
        crossOrigin: 'The request was refused. Please reload the page and try again.',
        signupRefused:
          'Signup is not open, or the request was refused. Please reload the page and try again.',
        network: 'No connection to the server. Please check your network and try again.',
        generic: 'Something went wrong. Please try again.',
        wrongPassword: 'The current password is not correct.',
        tokenInvalid: 'This link is not valid any more. It has expired or was used already.',
        linkUsedUp:
          'The change may not have gone through, and this link is used up. Please request a new link.',
        stale: 'The account changed while the request ran. Nothing was changed. Please try again.',
        passwordUnknown:
          'The change may not have gone through. Please log in with the new password to find out.',
        sessionEnded: 'Your session has ended. Please log in again and try once more.',
        rateLimitedWait: 'Too many attempts. Please try again {wait}.',
        passwordInvalid: 'This password cannot be used.',
        emailInvalid: 'This email address is not valid.',
      },
    },
    contact: {
      title: 'Contact',
      field: {
        name: 'Name',
        email: 'Email address',
        message: 'Message',
        honeypot: 'Leave this field empty',
      },
      wait: {
        minute: 'in about a minute',
        minutes: 'in about {n} minutes',
        hour: 'in about an hour',
        hours: 'in about {n} hours',
      },
      privacy: 'Privacy policy',
      privacyIntro: 'How your details are handled:',
      submit: 'Send message',
      sending: 'Sending your message',
      success: 'Thank you. Your message was sent.',
      another: 'Write another message',
      failure: 'Sending failed.',
      unavailable: 'The contact form is not available.',
      error: {
        required: 'Please fill in this field.',
        tooLong: 'This is too long. At most {max} characters are allowed.',
        invalidChars: 'This contains characters that are not allowed.',
        nonAsciiEmail:
          'Please use an email address without umlauts or other special characters, such as ä, ö, ü, ß or é.',
        invalid: 'This is not valid.',
        consentRequired: 'Please agree before sending.',
        invalidRequest: 'The form could not be accepted. Please check your input and try again.',
        notConfigured: 'The contact form is not set up yet. Please try again later.',
        powRequired: 'The spam check is missing. Nothing was sent. Please send the form again.',
        powInvalid: 'The spam check failed. Nothing was sent. Please send the form again.',
        powExpired: 'The spam check ran out of time. Nothing was sent. Please send the form again.',
        powTooFast: 'The form was sent too fast. Please wait a moment and send it again.',
        powReplay: 'The spam check was already used. Nothing was sent. Please send the form again.',
        powBusy: 'The server is busy right now. Nothing was sent. Please try again in a moment.',
        powBusyWait: 'The server is busy right now. Nothing was sent. Please try again {wait}.',
        mailLimit:
          'The form has reached its limit of messages for now. Nothing was sent. Please try again later.',
        mailLimitWait:
          'The form has reached its limit of messages for now. Nothing was sent. Please try again {wait}.',
        sendFailed:
          'Your message may not have been sent. Please check before you send it again or write by another way.',
        rateLimited: 'Too many messages. Please wait a few minutes and try again.',
        rateLimitedWait: 'Too many messages. Please try again {wait}.',
        tooLarge: 'The message is too large to send.',
        refused: 'The request was refused. Please reload the page and try again.',
        solver:
          'The spam check could not run in this browser. Nothing was sent. Please reload the page or try another browser.',
        network: 'No connection to the server. Please check your network and try again.',
        generic: 'Something went wrong. Please try again.',
      },
    },
    waitlist: {
      title: 'Waitlist',
      field: {
        email: 'Email address',
        honeypot: 'Leave this field empty',
      },
      privacy: 'Privacy policy',
      privacyIntro: 'How your details are handled:',
      submit: 'Join the waitlist',
      solving: 'Running the spam check in your browser. This takes a few seconds.',
      sending: 'Sending your request',
      success:
        'Almost done. Please check your inbox and confirm your address with the link in the mail. An address that is already on the list gets no new mail.',
      another: 'Use another address',
      failure: 'The request failed.',
      unavailable: 'The waitlist form is not available.',
      noscript:
        'This form needs JavaScript, because it runs a spam check in your browser. Please turn on JavaScript to join the waitlist.',
      unsupported:
        'This browser cannot run the spam check this form needs. Please use a current browser to join the waitlist.',
      error: {
        required: 'Please enter your email address.',
        tooLong: 'This is too long. At most {max} characters are allowed.',
        invalidChars: 'This contains characters that are not allowed.',
        nonAsciiEmail:
          'Please use an email address without umlauts or other special characters, such as ä, ö, ü, ß or é.',
        invalid: 'This is not a valid email address.',
        consentRequired: 'Please agree before you join.',
        invalidRequest: 'The form could not be accepted. Please check your input and try again.',
        notConfigured: 'The waitlist is not set up yet. Please try again later.',
        powRequired: 'The spam check is missing. Nothing was sent. Please send the form again.',
        powInvalid: 'The spam check failed. Nothing was sent. Please send the form again.',
        powExpired: 'The spam check ran out of time. Nothing was sent. Please send the form again.',
        powTooFast: 'The form was sent too fast. Please wait a moment and send it again.',
        powReplay: 'The spam check was already used. Nothing was sent. Please send the form again.',
        powBusy: 'The server is busy right now. Nothing was sent. Please try again in a moment.',
        powBusyWait: 'The server is busy right now. Nothing was sent. Please try again {wait}.',
        mailLimit:
          'The waitlist has reached its limit of mails for now. Nothing was sent. Please try again later.',
        mailLimitWait:
          'The waitlist has reached its limit of mails for now. Nothing was sent. Please try again {wait}.',
        rateLimited: 'Too many requests. Please wait a few minutes and try again.',
        rateLimitedWait: 'Too many requests. Please try again {wait}.',
        tooLarge: 'The request is too large to send.',
        refused: 'The request was refused. Please reload the page and try again.',
        solver:
          'The spam check could not run in this browser. Nothing was sent. Please reload the page or try another browser.',
        network: 'No connection to the server. Please check your network and try again.',
        generic: 'Something went wrong. Please try again.',
      },
    },
    mcp: {
      title: 'MCP access',
      intro:
        'Connect an AI client to your account over MCP. A token acts as you, so keep it private.',
      endpoint: {
        label: 'Endpoint',
        copy: 'Copy endpoint',
        copied: 'Endpoint copied',
      },
      tools: {
        title: 'Tools',
      },
      scopes: {
        title: 'Scopes',
      },
      tokens: {
        title: 'Tokens',
        empty: 'No token yet.',
        created: 'Created {date}',
        expires: 'Expires {date}',
        status: {
          active: 'Active',
          expired: 'Expired',
          revoked: 'Revoked',
        },
      },
      mint: {
        title: 'Create a token',
        name: 'Name',
        scope: 'Scope',
        lifetime: 'Lifetime',
        days: {
          one: '1 day',
          many: '{n} days',
        },
        submit: 'Create token',
        busy: 'Creating the token',
        limit: 'You have reached the limit of {n} tokens. Revoke one to create another.',
      },
      secret: {
        title: 'Your new token',
        warning: 'Copy it now. It is shown once and cannot be read again.',
        copy: 'Copy token',
        copied: 'Token copied',
        done: 'I have copied it',
      },
      copyFailed: 'Copying failed. Select the text and copy it by hand.',
      revoke: {
        submit: 'Revoke',
        dialogTitle: 'Revoke this token?',
        dialogMessage: 'Clients that use {name} stop working at once. This cannot be undone.',
        confirm: 'Revoke token',
        busy: 'Revoking the token',
      },
      connect: {
        title: 'Connect a client',
        intro:
          'Add this block to the client configuration and replace the placeholder with your token.',
        client: 'Client',
        envHint:
          'This block reads the token from the environment variable {name}. Set it to your token.',
        copy: 'Copy configuration',
        copied: 'Configuration copied',
      },
      problem: {
        failed: 'The request failed. Try again.',
        rateLimited: 'Too many requests. Wait a moment and try again.',
        tokenLimit:
          'The token was not created. You hold {n} tokens that are not revoked, expired ones included. Revoke one and try again.',
      },
    },
  },
}

export default en
