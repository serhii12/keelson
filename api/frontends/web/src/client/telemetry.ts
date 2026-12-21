const hex = (bytes: number): string =>
  Array.from(crypto.getRandomValues(new Uint8Array(bytes)), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");

const pageTraceId = hex(16);

// One trace ID per page load, so the server's log lines for one visit share a trace.
export const traceparent = (): string => `00-${pageTraceId}-${hex(8)}-01`;
