// Maps a failed template save/create response to an admin-readable sentence.
// The backend detail is kept for 400 (it's the YAML / ui-spec validation
// message the author needs) and for the generic fallback; 409 and 403 get a
// portal-concept explanation instead of a raw JSON body.
//
// `t` is a `useTranslations("templates.editor")` instance.
import type { RequestFailure } from "@/components/ProblemMessage";
import { problemTitle } from "@/lib/problem";

type Translator = (key: string, values?: Record<string, string | number>) => string;

type SaveOptions = { creating?: boolean; metadata?: boolean };

/**
 * The failed save as ProblemMessage shows it (#6): the sentence below, the
 * body as sent, and whether the sentence already quotes the server's message.
 */
export async function saveFailure(
  t: Translator,
  res: Response,
  opts: SaveOptions = {},
): Promise<RequestFailure> {
  const body = (await res.text().catch(() => "")).trim();
  const quotesDetail = res.status === 400 || ![403, 409, 413, 429].includes(res.status);
  return {
    message: saveMessageFor(t, res.status, body, opts),
    status: res.status,
    body,
    at: new Date().toISOString(),
    omitDetail: quotesDetail,
  };
}

// `creating` marks POST /v1/templates — a brand-new template rather than a
// version of an existing one. It changes what a demo refusal means (#180).
export async function saveErrorMessage(t: Translator, res: Response, opts: SaveOptions = {}): Promise<string> {
  return (await saveFailure(t, res, opts)).message;
}

function saveMessageFor(t: Translator, status: number, body: string, { creating = false, metadata = false }: SaveOptions): string {
  // The kind is read from the whole body; only the sentence shown is the detail.
  const detail = problemDetail(body);
  switch (status) {
    case 409:
      return t("errors.draftExists");
    case 403:
      // Two refusals share the status. A demo account is refused as
      // `demo-restricted` — it holds the admin group, so "no permission"
      // sent the author looking for a role they already have (#180).
      //
      // And the demo gate refuses two different things. Creating a template
      // is off for demo accounts unless the install turns it on; editing is
      // refused only for templates the demo did not create. Telling someone
      // on the new-template screen that they "can only edit demo templates"
      // named a rule that was not what stopped them.
      if (problemTitle(body) === "demo-restricted") {
        if (metadata) return t("errors.demoMetadataRestricted");
        return creating ? t("errors.demoCreateRestricted") : t("errors.demoRestricted");
      }
      return t("errors.forbidden");
    case 400:
      return t("errors.invalid", { detail });
    case 413:
      // `payload-too-large` (#128). Not a validation failure: the same save
      // sent again is refused again, so the author has to make the template
      // smaller. Used to arrive as a 400 whose detail was Go's
      // "http: request body too large", which named no way out.
      return t("errors.payloadTooLarge");
    case 429:
      // The authoring routes are rate limited (issue #135), so this is
      // reachable on a real save. Without a case here it fell through to
      // `generic`, which prints the status and the Problem document — and
      // the one thing the author needs to know is that waiting fixes it.
      return t("errors.rateLimited");
    default:
      return t("errors.generic", { status, detail });
  }
}

// The BFF passes the Go API's body through unchanged, so a 400 arrives as a
// Problem document. Printed whole, the one sentence the author needs —
// "fields[0] (path `…`) has no label" — was buried in JSON; the preview had the
// same problem and #151 fixed it there. A body that is not a Problem is kept.
export function problemDetail(body: string): string {
  try {
    const p: unknown = JSON.parse(body);
    if (p && typeof p === "object" && typeof (p as { detail?: unknown }).detail === "string") {
      return (p as { detail: string }).detail;
    }
  } catch {
    // Not JSON: the text is the message.
  }
  return body;
}
