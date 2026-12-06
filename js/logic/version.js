/**
 * The running release, as the footer reports it.
 *
 * The SPA is static and ships no build stamp of its own, so the version comes
 * from the backend it talks to: `GET /healthz` answers
 * `{"status":"ok","version":"0.1.10"}`, where the pipeline passes the
 * repository's VERSION file as the image tag and as the build stamp. A copy with
 * no backend answers nothing and the footer simply omits the line.
 *
 * Pure and DOM-free: the caller passes the fetch it wants.
 */

/** The health endpoint on the chosen base; a null base means same origin. */
export function healthUrl(apiBase = null) {
  const base = typeof apiBase === 'string' ? apiBase.replace(/\/+$/, '') : '';
  return `${base}/healthz`;
}

/**
 * The footer's version line for a reported version: "Wersja 0.1.10" for a
 * release, "Wersja dev" for an unstamped build, "" for anything unusable (the
 * line is then left out instead of showing an empty label).
 *
 * @param {unknown} version
 * @returns {string}
 */
export function versionLabel(version) {
  const value = typeof version === 'string' ? version.trim() : '';
  if (value === '') return '';
  // A version is a tag or a hash: letters, digits, dots, dashes, underscores,
  // plus. Anything else is not something to print.
  if (!/^[A-Za-z0-9._+-]{1,64}$/.test(value)) return '';
  return `Wersja ${value}`;
}

/**
 * Ask the backend which release it is. Never throws: an unreachable backend, a
 * down one or a body without a version all answer null, so the footer keeps a
 * clean line.
 *
 * @param {typeof fetch} fetchImpl
 * @param {string} url
 * @returns {Promise<string | null>} the reported version, or null
 */
export async function fetchVersion(fetchImpl, url) {
  try {
    const response = await fetchImpl(url, { headers: { Accept: 'application/json' } });
    if (!response || !response.ok) return null;
    const data = await response.json();
    const version = typeof data?.version === 'string' ? data.version.trim() : '';
    return version === '' ? null : version;
  } catch {
    return null;
  }
}
