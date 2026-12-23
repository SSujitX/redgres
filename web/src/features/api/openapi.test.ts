import { describe, expect, it } from "vitest";
import { readOpenApi } from "./openapi";

const rows = "/api/v1/postgres/databases/{db}/rows";

function read(operation: object, method = "patch", path = rows) {
  return readOpenApi({ paths: { [path]: { [method]: operation } } })![0]!;
}

describe("readOpenApi", () => {
  it("takes nothing but a description of an API", () => {
    for (const other of [null, undefined, {}, "text", { error: { code: "internal" } }]) {
      expect(readOpenApi(other)).toBeNull();
    }
  });

  it("keeps every method of a path, reading first", () => {
    const operations = readOpenApi({ paths: { "/a": { delete: {}, get: {}, post: {} }, "/b": { put: {} } } })!;
    expect(operations.map((operation) => operation.id)).toEqual(["GET /a", "POST /a", "DELETE /a", "PUT /b"]);
  });

  it("lists the fields of the objects in a list, and makes an example that can be sent", () => {
    const operation = read({
      parameters: [
        { name: "db", in: "path", required: true, schema: { type: "string", description: "Name of the database" } },
        { name: "limit", in: "query", required: false, schema: { type: "integer", minimum: 1, maximum: 500 } },
        { name: "q", in: "query", required: true, schema: { type: "string" } },
      ],
      requestBody: {
        content: {
          "application/json": {
            schema: {
              type: "object",
              required: ["changes"],
              properties: {
                changes: {
                  type: "array",
                  maxItems: 100,
                  items: {
                    type: "object",
                    required: ["op", "set"],
                    properties: { op: { type: "string", enum: ["set", "remove"] }, set: { type: "object" }, ttl: { type: ["integer", "null"] } },
                  },
                },
                note: { type: "string" },
              },
            },
          },
        },
      },
    });
    expect(operation.fields.map((field) => [field.name, field.place, field.required, field.accepts])).toEqual([
      ["db", "path", true, "text"],
      ["limit", "address", false, "whole number, 1 to 500"],
      ["q", "address", true, "text"],
      ["changes", "body", true, "list, at most 100"],
      ["changes[].op", "body", true, "set, remove"],
      ["changes[].set", "body", true, "object"],
      ["changes[].ttl", "body", false, "whole number or null"],
      ["note", "body", false, "text"],
    ]);
    expect(operation.call).toEqual({
      method: "PATCH",
      path: "/api/v1/postgres/databases/DB/rows?q=Q",
      body: { changes: [{ op: "set", set: { COLUMN: "VALUE" } }] },
    });
  });

  it("leaves the stored name of a switch out of the text, because the page names it as System does", () => {
    const operation = read({
      description:
        "The old values are not kept. It works only while the change switch postgres_row_edit is on. Only the owner can turn it on, in the console under System. Send the ref.",
      "x-redgres": { switch: "postgres_row_edit", tool: "redgres_update_rows" },
    });
    expect(operation.description).toBe("The old values are not kept. Send the ref.");
    expect(operation.changeSwitch).toBe("postgres_row_edit");
    expect(operation.searchText).toContain("redgres_update_rows");
  });
});
