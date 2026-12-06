// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * The public surface of @ostendorf-cloud/govue.
 *
 * The stylesheets are not imported here: an app imports the base stylesheet and
 * at most one theme itself, so it decides the order and nothing is pulled in
 * that it did not ask for.
 *
 * This foundation is the token contract, the theme files, the theming composable,
 * the API client, the overlay components, the layout components, and the form
 * input components: a field wrapper, the text, select, checkbox, switch and
 * textarea controls, a button, and the useForm composable that ties them to a
 * submit.
 */

export { themeNames, useTheme } from './composables/useTheme'
export type { ColorMode, ThemeName, ThemeOptions, ThemeState } from './composables/useTheme'

// The API client, which is the only place an app calls fetch.
export { createClient } from './api/client'
export type {
  ApiClient,
  BearerAuthOptions,
  BearerClient,
  BearerMemoryAuthOptions,
  BearerStorageAuthOptions,
  ClientOptions,
  CookieAuthOptions,
  DeviceSession,
  HeadResult,
  RecoverySession,
  RecoverySignInCredentials,
  RequestOptions,
  SignInCredentials,
  SignInOptions,
  UploadOptions,
} from './api/client'
// The bearer mode of a native app: the token storage contract and its default.
export { createMemoryTokenStorage } from './api/tokenStorage'
export type { TokenStorage } from './api/tokenStorage'
export { ApiError, ErrorCode, isApiError } from './api/errors'
export type { ApiErrorPayload, ErrorCodeValue } from './api/errors'
export type {
  AccountInfo,
  DeleteResult,
  Enrolment,
  LoginResult,
  OidcLinkResult,
  OidcProvider,
  PasswordChangeResult,
  PasswordStepResult,
  Passkey,
  RecoveryCodesResult,
  RecoveryLoginResult,
  RevokeResult,
  SignupResult,
} from './api/account'

export {
  isBearerClient,
  isPasskeySupported,
  PasskeyError,
  usePasskey,
} from './composables/usePasskey'
export type {
  PasskeyErrorCode,
  PasskeyLoginOptions,
  PasskeyOptions,
  PasskeyState,
  PasskeyStatus,
} from './composables/usePasskey'

export { DEFAULT_SCROLL_THRESHOLD, useScrolled } from './composables/useScrolled'
export type { ScrolledOptions } from './composables/useScrolled'

export { useToasts } from './composables/useToasts'
export type { Toast, ToastInput, ToastKind, ToastState } from './composables/useToasts'

export { useForm } from './composables/useForm'
export type { FieldErrors, FormOptions, FormState, Touched } from './composables/useForm'

// The proof of work solver of the contact form. The worker file itself is never
// imported: lib/pow.ts starts it, and a bundler follows that call.
export { ChallengeError, createChallengeSolver, parseSalt, solveInWorker } from './lib/pow'
export type {
  ChallengeErrorKind,
  ChallengeSolver,
  ChallengeSolverOptions,
  PowChallenge,
  PowSolution,
  SolveFunction,
} from './lib/pow'

// The reader of a value that frontend.InjectMeta wrote into the page shell.
export { readMeta } from './lib/meta'

// The language layer: the plugin, the composables and the catalogue registry.
export { createGovueI18n, languageKey, pickLocale, useGovueText, useLanguage } from './i18n/plugin'
export type {
  ExistingI18n,
  GovueI18n,
  GovueI18nOptions,
  LanguageState,
  NamedValues,
} from './i18n/plugin'
export {
  catalogueFor,
  catalogues,
  DEFAULT_LOCALE,
  formalCatalogues,
  isLocaleCode,
  localeCodes,
} from './i18n/catalogues'
export type { Formality, LocaleCode } from './i18n/catalogues'
export type { MessageTree } from './i18n/messages'
export {
  hreflangLinks,
  localeFromPath,
  localizedPath,
  localizeRoutes,
  sitemapXml,
  validateRoutes,
} from './i18n/routes'
export type { LocalizedRoute, RouteDef } from './i18n/routes'
// The legal pages: paths, route records and footer links. No legal text.
export {
  LEGAL_PAGES,
  legalLinks,
  legalOrigin,
  legalPath,
  legalRouteDefs,
  legalRoutes,
} from './i18n/legal'
export type { LegalLink, LegalPage, LegalPages, LegalRouteRecord } from './i18n/legal'
export { LANGUAGE_STORAGE_KEY } from './i18n/languageStorage'
export type { LanguageStorageOption } from './i18n/languageStorage'

export { default as GovueAccountView } from './components/GovueAccountView.vue'
export { ACCOUNT_PAGE_CODES } from './components/accountPage'
export { default as GovueAgreementPage } from './components/GovueAgreementPage.vue'
export type {
  AgreementNote,
  AgreementParty,
  AgreementSection,
} from './components/GovueAgreementPage.vue'
export { default as GovueBadge } from './components/GovueBadge.vue'
export type { BadgeKind } from './components/GovueBadge.vue'
export { default as GovueButton } from './components/GovueButton.vue'
export { default as GovueCard } from './components/GovueCard.vue'
export type { CardAs, CardHeadingLevel } from './components/GovueCard.vue'
export type { HeadingLevel } from './components/headingLevel'
export { default as GovueCheckbox } from './components/GovueCheckbox.vue'
export { default as GovueContactForm } from './components/GovueContactForm.vue'
export {
  CONTACT_FIELD_CODES,
  CONTACT_LIMITS,
  CONTACT_REFUSAL_CODES,
} from './components/contactForm'
export { default as GovueConfirmDialog } from './components/GovueConfirmDialog.vue'
export { default as GovueDeleteForm } from './components/GovueDeleteForm.vue'
export { default as GovueDeleteRevoke } from './components/GovueDeleteRevoke.vue'
export { default as GovueDialog } from './components/GovueDialog.vue'
export { default as GovueEmailConfirm } from './components/GovueEmailConfirm.vue'
export { default as GovueEmailForm } from './components/GovueEmailForm.vue'
export { default as GovueEmptyState } from './components/GovueEmptyState.vue'
export { default as GovueErrorState } from './components/GovueErrorState.vue'
export { default as GovueField } from './components/GovueField.vue'
export { default as GovueFileInput } from './components/GovueFileInput.vue'
export type { FileRejection } from './components/fileInput'
export { default as GovueFooter } from './components/GovueFooter.vue'
export type { FooterLink } from './components/GovueFooter.vue'
export { default as GovueHeader } from './components/GovueHeader.vue'
export type { NavPlacement } from './components/GovueHeader.vue'
export { default as GovueInput } from './components/GovueInput.vue'
export { default as GovueLanguageSwitch } from './components/GovueLanguageSwitch.vue'
// The MCP client configuration blocks: data and the renderer, never a secret.
export {
  MCP_ENDPOINT_SLOT,
  MCP_TOKEN_PLACEHOLDER,
  MCP_TOKEN_SLOT,
  MCP_TOKEN_VARIABLE,
  mcpClientBlocks,
  renderMcpClientBlock,
} from './components/mcpClientBlocks'
export type {
  McpBlockLanguage,
  McpClientBlock,
  McpClientBlockId,
  McpTokenSource,
} from './components/mcpClientBlocks'
// The MCP section of an account settings page: no client, no request, the secret a prop.
export { default as GovueMcpAccess } from './components/GovueMcpAccess.vue'
export type {
  McpBusy,
  McpMint,
  McpProblem,
  McpScope,
  McpToken,
  McpTokenStatus,
  McpTool,
} from './components/mcpAccess'
export { default as GovueLegalPage } from './components/GovueLegalPage.vue'
export { default as GovueLoginForm } from './components/GovueLoginForm.vue'
export { default as GovueNav } from './components/GovueNav.vue'
export type { NavItem } from './components/GovueNav.vue'
export { default as GovueOidcLink } from './components/GovueOidcLink.vue'
export { default as GovuePasskeyButton } from './components/GovuePasskeyButton.vue'
export { default as GovuePasswordForm } from './components/GovuePasswordForm.vue'
export { default as GovuePage } from './components/GovuePage.vue'
export type { PageWidth } from './components/GovuePage.vue'
export { default as GovueRecoveryCodes } from './components/GovueRecoveryCodes.vue'
export { default as GovueSelect } from './components/GovueSelect.vue'
export { default as GovueSignupForm } from './components/GovueSignupForm.vue'
export { default as GovueSkeleton } from './components/GovueSkeleton.vue'
export type { SkeletonWidth } from './components/GovueSkeleton.vue'
export { default as GovueSkipLink } from './components/GovueSkipLink.vue'
export { default as GovueSwitch } from './components/GovueSwitch.vue'
export { default as GovueTextarea } from './components/GovueTextarea.vue'
export { default as GovueThemeSwitch } from './components/GovueThemeSwitch.vue'
export { THEME_STORAGE_KEY, THEME_ATTRIBUTE, MODE_ATTRIBUTE } from './composables/themeStorage'
export { default as GovueToastHost } from './components/GovueToastHost.vue'
export { default as GovueTotpEnrolment } from './components/GovueTotpEnrolment.vue'
export { default as GovueWaitlistForm } from './components/GovueWaitlistForm.vue'
export {
  WAITLIST_FIELD_CODES,
  WAITLIST_LIMITS,
  WAITLIST_REFUSAL_CODES,
} from './components/waitlistForm'
