// The API as the tests of src see it. A test adds the answers it needs with answer.
import { http, HttpResponse, type JsonBodyType } from "msw";
import { setupServer } from "msw/node";
import type { User } from "../src/auth";

export const server = setupServer();

const API = "http://gotail.test/admin/api";

export const superuser: User = { id: 1, email: "admin@example.com", first_name: "Ada", last_name: "Admin", is_superuser: true };

export function signedIn(user: User | null | "away" = superuser, more = {}) {
  if (user === "away") answer("get", "/me", { error: "The database does not answer." }, 503);
  else if (user) answer("get", "/me", { user, site_name: "Test site", ...more });
  else {
    answer("get", "/me", { error: "not signed in" }, 401);
    answer("get", "/setup", { open: false });
  }
}

type Method = "get" | "post" | "put" | "delete";
type Request = { query: string; body: any };

// answer replies to one path until the test ends, and returns the requests it got. body may
// be a function of the request.
export function answer(method: Method, path: string, body: JsonBodyType | ((r: Request) => JsonBodyType | Response | Promise<Response>), status = 200) {
  const got: Request[] = [];
  server.use(
    http[method](API + path, async ({ request }) => {
      const text = await request.text();
      const r = { query: new URL(request.url).search, body: text ? JSON.parse(text) : undefined };
      got.push(r);
      const reply = typeof body === "function" ? await body(r) : body;
      return reply instanceof Response ? reply : HttpResponse.json(reply, { status });
    })
  );
  return got;
}
