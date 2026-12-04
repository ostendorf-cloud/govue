// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package page is the Go side of the account page: the routes behind the
// controls of a signed in person, over interfaces the site implements. It owns
// no schema.
//
// A control is on when its marker field of [Config] is set: Password for the
// password form, Pending for the mail change, DeleteData for the deletion and
// OIDC for the OIDC link. [New] refuses a control that is on and lacks a field
// it needs, with an error that names the field. It never turns a control off
// silently. [Handlers.Info] reports what is on.
//
// The password change is [account.Handlers.ChangePassword], mounted by the
// site as before. The wrong password budget is shared by the routes that check
// the current password: the site passes one [ratelimit.Limiter] to
// [Config.AccountLimiter] and to [account.HandlerConfig.AccountLimiter], and
// both count under [account.WrongPasswordKey]. A nil field gets a limiter that
// belongs to the page alone, and the budget is then not shared. New logs a
// warning when the password form or the mail change is on and the limiter is
// private to the page.
//
// # The mail change
//
// [Handlers.Email] takes the current password and a new address and answers
// 202 with one body for a free address, a taken one, the caller's own and a
// refused resend. The mail leaves after the answer, in a goroutine, so a site
// calls [Handlers.Wait] at shutdown. [Handlers.EmailConfirm] takes the token
// of the link and nothing else. It needs no session and starts none, since the
// link is often opened on another device, so a site mounts it outside the
// session bound CSRF middleware, behind a per client rate limit. It keeps the
// origin check. A confirmed change sends a notice to the old address, which
// holds no token and no link. [Config.Changed] runs after the change, with no
// request, for a site that ends sessions or keeps its own copy of the login.
// The ceiling of mails per hour and the limit per mailbox are per process.
//
// # The OIDC link
//
// [Handlers.OIDCLink] answers POST for a signed in cookie session with the
// address of the identity provider and stores a login with [oidc.Login.Link]
// set in the login cookie, which holds no account id. A bearer client is
// refused. The finish is [Handlers.OIDCLinkHandlers]: the site keeps one
// callback route, reads the login cookie there and sends a login with Link set
// to the Callback of these handlers and any other login to its own sign in
// handlers. The finish takes the account from the current session of its own
// request, calls [OIDCLinks.Link] with the issuer of the provider and the
// subject of the verified token, and starts no session. Every failure, a taken
// identity and a missing session among them, redirects to [OIDCConfig.Landing]
// with link=failed and names no cause. Success redirects with link=done.
//
// A site with several providers sets [OIDCConfig.Providers] to an [oidc.Set]
// instead of Provider, and the two are exclusive. The start takes the body
// {"provider": "<name>"}, which may be left out only for a set of one, and an
// unknown name is a 400. The login stores the name. The finish is
// [Handlers.OIDCLinkSetHandlers], whose Callback takes the name of the route
// the provider redirected to, and it refuses a login that another provider
// started. The info answer lists the providers as name and label, so the view
// shows one button per provider. The issuer comes from the verified token, so
// the same subject at two providers is two identities.
//
// # The identity list and the unlink
//
// A site that implements [OIDCIdentities], usually on the value it passes as
// [OIDCConfig.Links], sets [OIDCConfig.Identities]. That is an explicit field
// and no type assertion on Links, so a wrapped store never changes behaviour
// by accident. The info answer then carries oidc.unlink and oidc.identities,
// a list of id, provider and label. The id is the opaque handle of the site.
// The label is the provider name the site shows, never a subject, an issuer
// or an address, and an identity of an issuer the page does not know has an
// empty name.
//
// [Handlers.OIDCUnlink] removes one identity. It needs a cookie session, the
// CSRF chain of the site and the current password, and it refuses a bearer
// client with 403. A password that is wrong, or that the account does not
// have, gets the same 403 and spends a token of the wrong password budget.
// Signing in again through the provider as the proof for an account without
// a password is not covered here and is a follow up. An unknown handle, or one
// of another account, is 404. The last sign in method of an account without a
// password hash is refused with 409 and [CodeLastSignInMethod]. The adapter
// must make that check and the removal one atomic step, see
// [OIDCIdentities.Unlink], and [pagetest] runs a concurrent test for it.
//
// [OIDCConfig.Changed] is the audit hook. It gets the account id and
// [OIDCLinked] or [OIDCUnlinked] after the change stands, and nothing else.
// The link finish calls it for a repeat of an identity the account held
// already as well.
//
// # Registration through a provider
//
// A first sign in through a provider has no local account yet. [OIDCRegistrar]
// is the helper of the site's sign in callback: after the exchange the site
// calls [OIDCRegistrar.Resolve] with the verified [oidc.Identity] and starts the
// session of the account it returns. The identity is the pair of issuer and
// subject, so the same subject at two providers is two identities.
//
// An identity that is linked to an account signs in as that account, with no
// further question. For an identity without one, Resolve asks
// [OIDCRegistrarConfig.AllowRegistration] first, the registration switch of the
// site, which is also the function the site uses for the local signup. A site
// whose policy is open registration returns nil while its setting is on, one that
// only closes on request returns an error when it is closed, one that takes
// everybody returns nil, and one that creates no account through a provider
// returns an error always. Then the token must carry an email address that the
// provider marked as verified ([oidc.Identity.EmailVerified]), or the sign in is
// refused with [ErrEmailMissing] or [ErrEmailUnverified]. The address becomes the
// login, or the one [OIDCRegistrarConfig.Fields] builds from it, which is also
// where a site refuses an address, for example by domain. The account has no
// password and no second factor.
//
// An address that an account holds already is refused with [ErrEmailTaken], and
// nothing is linked. An identity is never linked to an existing account by its
// address, since that would hand the account to whoever controls a mailbox at
// the provider. The person signs in with the account's own login and adds the
// provider on the account page, where the link takes the account from the
// session. The callback answers every refusal like a failed sign in and logs the
// cause, so a visitor learns nothing about the accounts of the site.
//
// The site implements [OIDCAccounts] over its own tables: the account behind an
// identity, and one atomic step that creates the account and its link. The
// store's own uniqueness over the login and over the pair of issuer and subject
// decides a race, so two first sign ins of one identity create one account and
// the other signs in as it. An account with a queued deletion is unknown to
// AccountOf, like on every sign in path.
//
// The adapter removes the links of an account together with the account, for
// example with a foreign key that deletes them. A link that stays behind makes
// [OIDCAccounts.Register] answer [ErrIdentityLinked] for that identity forever,
// so the person could never sign in again. The login of a new account is
// compared with the verified address by [account.FoldLogin], which folds the
// ASCII letters only, and the store's uniqueness over the login should fold
// the same way, so an address that differs in letter case is the same address.
//
// # The account deletion
//
// [Handlers.Delete] needs [Config.DeleteData], [Config.Sender], [Config.From],
// [Config.RevokeURL] and [Texts.Deletion]. It takes the account from the
// session, checks the current password, asks [Config.AllowDelete], queues the
// deletion with a revoke token and a due time [Config.DeleteGrace] away
// (seven days by default, at least one hour), ends every session and sends the
// notice after the answer. The answer is 200 with due and sessions_ended. A
// repeat of the request finds no session and answers 401 through
// [Config.CurrentIdentity], sends no mail and spends no wrong password budget.
//
// The revoke token is 32 random bytes under a domain separator of its own, and
// only its hash is stored. [Handlers.DeleteRevoke] takes the token and nothing
// else. It needs no session, starts none and keeps the origin check, so a site
// mounts it outside the session bound CSRF middleware, behind a per client
// rate limit. It clears the queue, then ends every session of the account.
// Between those two calls a request that already passed the session lookup can
// still run, and that is the one window of the revoke. Every unknown, used or
// late token answers token_invalid, and an account the job has claimed is late
// whatever the clock says. A store failure answers 500 and leaves the
// token intact, so the same link works on a retry.
//
// [RunDeletions] removes the accounts that are due. It is one shot for an
// external cron: the site writes a small program that calls it once and exits
// non zero on an error, and its own chart holds the CronJob. govue ships no
// binary and the package starts no goroutine and no ticker. A run claims the
// due accounts in batches of 100 through [Store.ClaimDeletions], hides them
// from an overlapping run for [JobConfig.Lease] (15 minutes by default, at
// least one minute), calls [JobConfig.DeleteData] and then [Store.DeleteAccount]
// for each, handles every id once, logs a failure by type and goes on. It
// returns the number of accounts removed and the failures joined. DeleteData
// must tolerate a repeat.
//
// The package imports no session package. It takes a logger and never builds
// one that writes: a nil [Config.Logger] discards.
//
// # The site's stores
//
// govue ships no SQL store. [Store] is the user store of the account page, next
// to [account.Store], and [PendingStore] keeps the token of a mail change.
// [MemoryStore] is the shipped PendingStore. It is per process, so a site with
// several replicas implements the interface over its own database.
//
// Whoever signs in must treat an account with a queued deletion as unknown, on
// every path: password and TOTP, passkey, OIDC, and the lookup of an existing
// session. The schema below keeps the queue state in the account table of the
// site, so one condition, deletion_due IS NULL, belongs in each of those
// lookups.
//
// A schema for PostgreSQL. The account table is the site's. Only the new
// columns are shown. Every hash is the 32 bytes of a [TokenHash].
//
//	ALTER TABLE accounts
//	    ADD COLUMN deletion_hash          bytea UNIQUE CHECK (octet_length(deletion_hash) = 32),
//	    ADD COLUMN deletion_due           timestamptz,
//	    ADD COLUMN deletion_claimed_until timestamptz,
//	    ADD CONSTRAINT deletion_hash_with_due CHECK ((deletion_hash IS NULL) = (deletion_due IS NULL));
//	CREATE INDEX accounts_deletion_due ON accounts (deletion_due) WHERE deletion_due IS NOT NULL;
//
//	CREATE TABLE account_email_changes (
//	    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
//	    account_id text NOT NULL UNIQUE,
//	    old_login  text NOT NULL,
//	    new_login  text NOT NULL,
//	    expires_at timestamptz NOT NULL
//	);
//	CREATE INDEX account_email_changes_expires ON account_email_changes (expires_at);
//
// The deletion hash and the due time are set together or not at all, so a
// queue never exists without its token and a token never without its queue.
// Each method is one statement, or one transaction where it says so:
//
//   - LoginTaken: SELECT EXISTS (SELECT 1 FROM accounts WHERE login = $1). It
//     counts any account, the caller's own included. The mail change handler
//     answers the own login case before it calls this.
//   - SetLogin: UPDATE accounts SET login = $3 WHERE id = $1 AND login = $2
//     AND deletion_due IS NULL. No row changed, or a unique violation on the
//     login, is [ErrConflict]. Any other error is a store failure.
//   - QueueDeletion: one statement, so a concurrent request cannot slip in
//     between the write and the read:
//     WITH queued AS (UPDATE accounts SET deletion_hash = $2, deletion_due = $3
//     WHERE id = $1 AND deletion_due IS NULL RETURNING deletion_due)
//     SELECT true, deletion_due FROM queued UNION ALL SELECT false,
//     deletion_due FROM accounts WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM
//     queued). The first row says queued true with the due time given. The
//     second says queued false with the stored due time. No row at all means
//     the account does not exist, and that is a store error, never queued
//     false.
//   - ClearDeletion: UPDATE accounts SET deletion_hash = NULL, deletion_due =
//     NULL, deletion_claimed_until = NULL WHERE deletion_hash = $1 AND
//     deletion_due > $2 AND deletion_claimed_until IS NULL RETURNING id. A
//     claimed account is late whatever the clock says, because the job deletes
//     its data from the claim on. No row is [ErrNotFound].
//   - ClaimDeletions: UPDATE accounts SET deletion_claimed_until = $3
//     WHERE id IN (SELECT id FROM accounts WHERE deletion_due <= $1 AND
//     (deletion_claimed_until IS NULL OR deletion_claimed_until <= $1) ORDER
//     BY deletion_due LIMIT $2 FOR UPDATE SKIP LOCKED) RETURNING id. Here $1
//     is now, $2 the limit and $3 now plus the lease, computed in Go.
//   - DeleteAccount: in one transaction, remove the rows that belong to the
//     account, the OIDC links and the session rows among them, and then the
//     account itself with WHERE id = $1 AND deletion_due <= $2, or anonymise
//     it. It acts only on an account that is still queued and due.
//
// The pending table is read and written in these statements:
//
//   - Put: one statement, INSERT INTO account_email_changes (token_hash,
//     account_id, old_login, new_login, expires_at) VALUES (...) ON CONFLICT
//     (account_id) DO UPDATE SET token_hash = EXCLUDED.token_hash, old_login =
//     EXCLUDED.old_login, new_login = EXCLUDED.new_login, expires_at =
//     EXCLUDED.expires_at. A DELETE then an INSERT would hit the unique
//     constraint of account_id when two Puts of one account run together.
//   - Take: DELETE FROM account_email_changes WHERE token_hash = $1 AND
//     expires_at > $2 RETURNING account_id, old_login, new_login, expires_at.
//     The delete and the read are one step, so a token works once. No row is
//     [ErrNotFound].
//   - Drop: DELETE FROM account_email_changes WHERE account_id = $1.
//
// An index on expires_at lets a site delete expired rows with its own job. The
// package starts none.
//
// [MemoryDeletions] is the deletion half of a [Store] in process memory, for
// tests and the example. It knows no accounts, so a site's store embeds it and
// checks the accounts itself. The package pagetest holds the conformance suite
// of a site: [github.com/ostendorf-cloud/govue/account/page/pagetest.Run]
// drives the deletion through the handlers over the site's own sign in paths.
//
// This schema and these statements follow the PostgreSQL documentation. They
// have not been run against a server.
package page
