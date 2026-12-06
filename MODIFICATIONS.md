# Modifications

This repository is untoken, a modified version of new-api (https://github.com/QuantumNous/new-api), Copyright (c) QuantumNous and contributors, licensed under the GNU Affero General Public License v3.0 with the additional terms in [NOTICE](NOTICE).

As required by AGPLv3 section 7(c), the changes made in this fork are listed below. In the backend (Go code), the sign-up email code, the default site name, the type of the gateway's own errors, two response headers, the redirect address of third-party sign-in and the name of Epay top-up orders are changed.

| File | Change | Since |
|---|---|---|
| `web/src/styles/brand.css` | New file: untoken colors and corner radius for the default theme preset (light and dark), the untoken typefaces for the Auto font choice and for monospace text, the layout and type of the public pages' header, the site name and version in the console's top bar, and the look of the logo, the sign-in pages, Model Square and About (styles only) | `v1.0.0-rc.51-brand.1`; colors changed in `v1.0.0-rc.51-brand.2`; radius, typefaces and page styles added in `v1.0.0-rc.51-brand.3`; header widths changed in `v1.0.0-rc.51-brand.4` |
| `web/src/styles/brand-fonts/` | New files: the Geist and Geist Mono fonts by Vercel, unmodified, with their license (`OFL.txt`, SIL Open Font License 1.1) | `v1.0.0-rc.51-brand.3` |
| `web/src/styles/index.css` | One line that imports `brand.css` after the theme presets | `v1.0.0-rc.51-brand.1` |
| `web/public/brand/untoken-mark.svg` | New file: the untoken logo, which the site settings can point to | `v1.0.0-rc.51-brand.2` |
| `controller/misc.go` | The sign-up email code is 6 random digits from `crypto/rand` instead of 6 hexadecimal characters | `v1.0.0-rc.52-brand.2` |
| `common/verification.go` | The fifth wrong guess at a sign-up email code deletes it, so a new code has to be sent; checking and spending a code share one constant-time comparison. Password reset tokens have no such limit | `v1.0.0-rc.52-brand.2` |
| `controller/user.go` | Sign-up spends the email code right before the account is created, so a code works only once; spaces around a pasted code are ignored | `v1.0.0-rc.52-brand.2` |
| `controller/register_verification_code_test.go` | New file: tests for the sign-up email code | `v1.0.0-rc.52-brand.2` |
| `web/index.html` | The page title and description are untoken's, so the browser tab, link previews and search results show them before the console has loaded | `v1.0.0-rc.52-brand.3` |
| `web/public/favicon.ico` | The untoken icon replaces the new-api icon | `v1.0.0-rc.52-brand.3` |
| `web/src/lib/constants.ts` | The default site name and logo, shown until the site settings have loaded, are untoken's | `v1.0.0-rc.52-brand.3` |
| `web/src/components/layout/components/system-brand.tsx`, `web/src/components/layout/components/footer.tsx` | The site name and logo fall back to the defaults in `constants.ts` instead of their own copies of the new-api name and logo | `v1.0.0-rc.52-brand.3` |
| `web/src/features/errors/general-error.tsx` and its test | The error page's Report an issue button emails untoken support instead of opening the new-api issue tracker | `v1.0.0-rc.52-brand.3` |
| `web/src/i18n/locales/*.json` | The error page's text points to support, in all seven languages; the Chinese text for editing an API key no longer says New API | `v1.0.0-rc.52-brand.3` |
| `relaykit/types/error.go`, `controller/billing.go`, `controller/plugin_protocol.go`, `controller/plugin_protocol_image.go`, `controller/relay.go`, `middleware/utils.go`, `service/error.go`, and two tests in `middleware/` | Errors raised by the gateway itself have the type `gateway_error` instead of `new_api_error` | `v1.0.0-rc.52-brand.3` |
| `common/constants.go` | The default site name, used until the site settings are saved, is untoken; the response header with the request id is `X-Request-Id` instead of `X-Oneapi-Request-Id` | `v1.0.0-rc.52-brand.3` |
| `middleware/cors.go` | Responses no longer carry the `X-New-Api-Version` header | `v1.0.0-rc.52-brand.3` |
| `oauth/redirect.go`, `oauth/generic.go`, `oauth/oidc.go`, `oauth/discord.go` | Sign-in through a custom OAuth provider, OIDC or Discord exchanges the code with the origin the sign-in started on, when that origin is listed in the `OAUTH_REDIRECT_ORIGINS` environment variable (comma separated), so the console can be served on more than one host name. Any other request uses the server address, as before | `v1.0.0-rc.52-brand.4` |
| `oauth/redirect_test.go` | New file: tests for the sign-in redirect address | `v1.0.0-rc.52-brand.4` |
| `web/src/features/auth/components/custom-oauth-icon.tsx` | New file: shows the image set as a custom OAuth provider's icon when the setting is a path on the site or an http(s) address, and a fallback otherwise or when the image does not load. It replaces the image-only version that was local to the admin's user bindings dialog | `v1.0.0-rc.52-brand.5` |
| `web/src/features/auth/components/oauth-providers.tsx`, `web/src/features/security/components/account-bindings.tsx`, `web/src/features/users/components/dialogs/user-binding-dialog.tsx` | The sign-in and sign-up buttons and the account bindings show a custom provider's icon image next to its name, as they do for the built-in providers; the admin's user bindings dialog uses the shared component | `v1.0.0-rc.52-brand.5` |
| `web/public/brand/google.svg` | New file: the Google "G" from Google's Sign in with Google branding assets, without the button around it, for the icon setting of a Google provider (`/brand/google.svg`) | `v1.0.0-rc.52-brand.5` |
| `web/src/features/auth/components/__tests__/custom-oauth-icon.test.tsx`, `web/src/features/security/__tests__/page.test.tsx` | New test file for the icon on the sign-in buttons, and one more test for the icon in the account bindings | `v1.0.0-rc.52-brand.5` |
| `controller/topup.go` | An Epay top-up order is named after what it sells, the site name followed by "API 调用额度" (API credit), instead of `TUC` and the amount: payment services that follow the Epay protocol ask for a name that says what is sold | `v1.0.0-rc.52-brand.6` |
| `MODIFICATIONS.md` | This file | `v1.0.0-rc.51-brand.1` |
| `.github/workflows/brand-sync.yml` | New file: moves the brand commits onto each upstream release, then builds, tests and publishes the image. The workflows inherited from upstream are kept unchanged but disabled in this repository | `v1.0.0-rc.51-brand.1` |

The attribution required by NOTICE is kept unchanged: "Frontend design and development by New API contributors." and the link to the original project. The default About page also keeps the new-api name and link. Elsewhere, the untoken name and logo come from the site settings and from the defaults listed above.

The source of each published image is the git tag of the same name in this repository: `<upstream version>-brand.<n>`.
