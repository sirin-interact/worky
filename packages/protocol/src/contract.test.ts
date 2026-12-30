// Compares the types in messages.ts with testdata/contract.json, which the
// daemon's side writes from its own types.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import ts from "typescript";

import * as agent from "./agent.ts";
import * as frames from "./frames.ts";
import * as messages from "./messages.ts";

const contract: {
  methods: Record<string, unknown>;
  events: Record<string, unknown>;
  types: Record<string, unknown>;
  numbers: Record<string, number>;
} = JSON.parse(readFileSync(new URL("../testdata/contract.json", import.meta.url), "utf8"));

const file = fileURLToPath(new URL("messages.ts", import.meta.url));
const program = ts.createProgram([file], { strict: true, noEmit: true, target: ts.ScriptTarget.ES2022, types: [] });
const checker = program.getTypeChecker();
const source = program.getSourceFile(file)!;
const exported = new Map(
  checker.getExportsOfModule(checker.getSymbolAtLocation(source)!).map((symbol) => [symbol.name, symbol]),
);

function named(name: string): ts.Type {
  const symbol = exported.get(name);
  assert.ok(symbol, `messages.ts exports no ${name}`);
  return checker.getDeclaredTypeOfSymbol(symbol);
}

function property(type: ts.Type, name: string): ts.Type {
  const symbol = type.getProperty(name);
  assert.ok(symbol, `no ${name}`);
  return checker.getTypeOfSymbol(symbol);
}

const has = (type: ts.Type, flags: ts.TypeFlags) => (type.flags & flags) !== 0;

/** Describes a type in the words of contract.json. */
function shape(type: ts.Type): unknown {
  if (type.isUnion()) {
    const parts = type.types.filter((t) => !has(t, ts.TypeFlags.Undefined));
    const rest = parts.filter((t) => !has(t, ts.TypeFlags.Null));
    if (rest.every((t) => t.isStringLiteral())) {
      const oneOf = { oneOf: rest.map((t) => (t as ts.StringLiteralType).value).sort() };
      return rest.length < parts.length ? { nullable: oneOf } : oneOf;
    }
    const shapes = new Set(rest.map((t) => JSON.stringify(shape(t))));
    assert.equal(shapes.size, 1, `a union of different things: ${checker.typeToString(type)}`);
    const only = JSON.parse([...shapes][0]!);
    return rest.length < parts.length ? { nullable: only } : only;
  }
  if (has(type, ts.TypeFlags.StringLike)) return "string";
  if (has(type, ts.TypeFlags.NumberLike)) return "number";
  if (has(type, ts.TypeFlags.BooleanLike)) return "boolean";
  if (has(type, ts.TypeFlags.Unknown)) return "unknown";
  if (checker.isArrayType(type)) return [shape(checker.getTypeArguments(type as ts.TypeReference)[0]!)];
  const index = type.getStringIndexType();
  if (index && !has(index, ts.TypeFlags.Never)) return { map: shape(index) };
  return Object.fromEntries(
    type.getProperties().map((symbol) => [
      symbol.name + (symbol.flags & ts.SymbolFlags.Optional ? "?" : ""),
      shape(checker.getTypeOfSymbol(symbol)),
    ]),
  );
}

const names = (type: ts.Type) => type.getProperties().map((symbol) => symbol.name).sort();

test("both sides have the same methods", () => {
  const methods = named("Methods");
  assert.deepEqual(names(methods), Object.keys(contract.methods).sort());
  for (const [name, theirs] of Object.entries(contract.methods)) {
    assert.deepEqual(shape(property(methods, name)), theirs, name);
  }
});

test("both sides have the same events", () => {
  const events = named("Events");
  assert.deepEqual(names(events), Object.keys(contract.events).sort());
  for (const [name, theirs] of Object.entries(contract.events)) {
    assert.deepEqual(shape(property(events, name)), theirs, name);
  }
});

test("both sides agree on the other messages", () => {
  for (const [name, theirs] of Object.entries(contract.types)) {
    assert.deepEqual(shape(named(name)), theirs, name);
  }
});

test("both sides have the same limits and versions", () => {
  const ours: Record<string, unknown> = { ...messages, ...frames, ...agent };
  for (const [name, theirs] of Object.entries(contract.numbers)) {
    assert.equal(ours[name], theirs, name);
  }
});
