/** What the page needs from the API description of the server. The server makes it from its own routes. */

type Schema = {
  type?: string | string[];
  description?: string;
  enum?: unknown[];
  properties?: Record<string, Schema>;
  required?: string[];
  items?: Schema;
  minimum?: number;
  maximum?: number;
  minItems?: number;
  maxItems?: number;
};

type RawOperation = {
  summary?: string;
  description?: string;
  tags?: string[];
  security?: unknown[];
  parameters?: { name: string; in: string; required?: boolean; schema?: Schema }[];
  requestBody?: { content?: Record<string, { schema?: Schema }> };
  "x-redgres"?: {
    capabilities?: string[];
    secret?: boolean;
    tool?: string | null;
    console_only?: string | null;
    switch?: string | null;
  };
};

export type Field = {
  name: string;
  /** Where it goes in the request. */
  place: "path" | "address" | "body";
  required: boolean;
  /** Its kind, and what it accepts. */
  accepts: string;
  about: string;
};

export type Operation = {
  id: string;
  method: string;
  path: string;
  area: string;
  summary: string;
  description: string;
  capabilities: string[];
  /** The answer holds a password. */
  secret: boolean;
  tool: string;
  /** Why no key may use it. */
  consoleOnly: string;
  changeSwitch: string;
  fields: Field[];
  /** An example: the address with its required values, and the body. */
  call: { method: string; path: string; body?: unknown };
  searchText: string;
};

const kinds: Record<string, string> = {
  string: "text",
  integer: "whole number",
  number: "number",
  boolean: "true or false",
  array: "list",
  object: "object",
  null: "null",
};

const typesOf = (schema: Schema) => (Array.isArray(schema.type) ? schema.type : schema.type ? [schema.type] : []);

function range(low: number | undefined, high: number | undefined): string {
  if (low !== undefined && high !== undefined) {
    return `${low} to ${high}`;
  }
  return low !== undefined ? `at least ${low}` : high !== undefined ? `at most ${high}` : "";
}

function accepts(schema: Schema): string {
  if (schema.enum) {
    return schema.enum.join(", ");
  }
  const kind = typesOf(schema)
    .map((type) => kinds[type] ?? type)
    .join(" or ");
  const limits = [range(schema.minimum, schema.maximum), schema.maxItems ? `at most ${schema.maxItems}` : ""].filter(Boolean);
  return [kind || "any value", ...limits].join(", ");
}

/** The fields of a body, and those of the objects in its lists as `changes[].op`. */
function bodyFields(schema: Schema | undefined, before = ""): Field[] {
  return Object.entries(schema?.properties ?? {}).flatMap(([name, field]) => [
    {
      name: before + name,
      place: "body" as const,
      required: schema?.required?.includes(name) ?? false,
      accepts: accepts(field),
      about: field.description ?? "",
    },
    ...bodyFields(field, `${before}${name}.`),
    ...bodyFields(field.items, `${before}${name}[].`),
  ]);
}

/** A value of the right kind. Capitals say that it is to be replaced. */
function example(name: string, schema: Schema): unknown {
  if (schema.enum) {
    return schema.enum[0];
  }
  switch (typesOf(schema)[0]) {
    case "integer":
    case "number":
      return schema.minimum ?? 1;
    case "boolean":
      return true;
    case "array":
      return [example(name, schema.items ?? { type: "string" })];
    case "object":
      return schema.properties ? exampleBody(schema) : { COLUMN: "VALUE" };
    default:
      return name.toUpperCase();
  }
}

function exampleBody(schema: Schema): Record<string, unknown> {
  const all = Object.entries(schema.properties ?? {});
  const required = all.filter(([name]) => schema.required?.includes(name));
  return Object.fromEntries((required.length > 0 ? required : all).map(([name, field]) => [name, example(name, field)]));
}

/** The page names the switch as System does, in a place of its own. */
const switchSentence = /It works only while the change switch \S+ is on\. Only the owner can turn it on, in the console under System\.\s*/;

const methods = ["get", "post", "put", "patch", "delete"];

function operation(method: string, path: string, raw: RawOperation): Operation {
  const about = raw["x-redgres"] ?? {};
  const parameters = raw.parameters ?? [];
  const body = raw.requestBody?.content?.["application/json"]?.schema;
  const query = parameters
    .filter((parameter) => parameter.in === "query" && parameter.required)
    .map((parameter) => `${parameter.name}=${encodeURIComponent(String(example(parameter.name, parameter.schema ?? {})))}`);
  const filled = path.replace(/\{([^}]+)\}/g, (_, name: string) => name.toUpperCase());
  const upper = method.toUpperCase();
  const found = {
    id: `${upper} ${path}`,
    method: upper,
    path,
    area: raw.tags?.[0] ?? "Server",
    summary: raw.summary ?? "",
    description: (raw.description ?? "").replace(switchSentence, "").trim(),
    capabilities: about.capabilities ?? [],
    secret: about.secret === true,
    tool: about.tool ?? "",
    consoleOnly: about.console_only ?? "",
    changeSwitch: about.switch ?? "",
    fields: [
      ...parameters.map((parameter) => ({
        name: parameter.name,
        place: parameter.in === "path" ? ("path" as const) : ("address" as const),
        required: parameter.required ?? false,
        accepts: accepts(parameter.schema ?? {}),
        about: parameter.schema?.description ?? "",
      })),
      ...bodyFields(body),
    ],
    call: {
      method: upper,
      path: query.length > 0 ? `${filled}?${query.join("&")}` : filled,
      ...(body ? { body: exampleBody(body) } : {}),
    },
  };
  return {
    ...found,
    searchText: [found.id, found.area, found.summary, found.description, found.tool, ...found.fields.map((field) => field.name)]
      .join("\n")
      .toLowerCase(),
  };
}

/** Every operation of the description, or null when it is none. */
export function readOpenApi(document: unknown): Operation[] | null {
  const paths = (document as { paths?: Record<string, Record<string, RawOperation>> } | null)?.paths;
  if (!paths) {
    return null;
  }
  return Object.entries(paths).flatMap(([path, item]) =>
    methods.filter((method) => item[method]).map((method) => operation(method, path, item[method])),
  );
}
