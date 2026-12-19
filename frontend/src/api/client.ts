export class APIError extends Error {
  status: number;
  data: unknown;
  code?: string;

  constructor(message: string, status: number, data: unknown, code?: string) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.data = data;
    this.code = code;
  }
}

export type UnauthorizedHandler = (error: APIError) => void;

let unauthorizedHandler: UnauthorizedHandler | null = null;

export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler;
}

export interface RequestOptions extends RequestInit {
  skipAuthRedirect?: boolean;
}

interface ParsedError {
  message: string;
  code?: string;
}

function parseError(data: unknown, fallback: string): ParsedError {
  if (typeof data === "string" && data.trim()) return { message: data };
  if (data && typeof data === "object") {
    const obj = data as Record<string, unknown>;
    let message = "";
    let code: string | undefined;
    const err = obj.error;
    if (typeof err === "string") {
      message = err;
    } else if (err && typeof err === "object") {
      const inner = err as Record<string, unknown>;
      if (typeof inner.message === "string") message = inner.message;
      else if (typeof inner.error === "string") message = inner.error;
      if (typeof inner.code === "string") code = inner.code;
    }
    if (!message && typeof obj.message === "string") message = obj.message;
    if (!message && typeof obj.detail === "string") message = obj.detail;
    if (!code && typeof obj.code === "string") code = obj.code;
    return { message: message || fallback || "Request failed", code };
  }
  return { message: fallback || "Request failed" };
}

export async function apiRequest<T>(
  path: string,
  options: RequestOptions = {},
): Promise<T> {
  const { skipAuthRedirect = false, ...init } = options;
  const headers = new Headers(init.headers);
  headers.set("X-Querion-UI", "1");
  if (!headers.has("Accept")) headers.set("Accept", "application/json");
  if (init.body && !(init.body instanceof FormData) && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }

  let response: Response;
  try {
    response = await fetch(path, {
      credentials: "same-origin",
      ...init,
      headers,
    });
  } catch (err) {
    throw new APIError(
      err instanceof Error ? err.message : "Network request failed",
      0,
      null,
    );
  }

  const text = await response.text();
  let data: unknown = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }

  if (!response.ok) {
    const parsed = parseError(data, response.statusText);
    const error = new APIError(parsed.message, response.status, data, parsed.code);
    if (response.status === 401 && !skipAuthRedirect && unauthorizedHandler) {
      unauthorizedHandler(error);
    }
    throw error;
  }
  return data as T;
}

export function apiGet<T>(path: string, options?: RequestOptions): Promise<T> {
  return apiRequest<T>(path, { ...options, method: "GET" });
}

export function apiPost<T>(
  path: string,
  body?: unknown,
  options?: RequestOptions,
): Promise<T> {
  return apiRequest<T>(path, {
    ...options,
    method: "POST",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

export function apiPut<T>(
  path: string,
  body?: unknown,
  options?: RequestOptions,
): Promise<T> {
  return apiRequest<T>(path, {
    ...options,
    method: "PUT",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

export function apiDelete<T>(
  path: string,
  body?: unknown,
  options?: RequestOptions,
): Promise<T> {
  return apiRequest<T>(path, {
    ...options,
    method: "DELETE",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

export function queryString(
  params: Record<string, string | number | boolean | undefined | null>,
): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === "") continue;
    search.set(key, String(value));
  }
  const encoded = search.toString();
  return encoded ? `?${encoded}` : "";
}

export function errorMessage(err: unknown, fallback = "Request failed."): string {
  if (err instanceof APIError) return err.message || fallback;
  if (err instanceof Error) return err.message || fallback;
  if (typeof err === "string" && err) return err;
  return fallback;
}

export function isForbidden(err: unknown): boolean {
  return err instanceof APIError && err.status === 403;
}
