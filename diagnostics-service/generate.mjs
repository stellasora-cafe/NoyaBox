// Generate standalone code at build time. Workers never evaluate schema code dynamically.
import Ajv from "ajv/dist/2020.js";
import standalone from "ajv/dist/standalone/index.js";
import { readFileSync, writeFileSync } from "node:fs";
const ajv = new Ajv({
  strictTypes: false,
  ownProperties: true,
  code: { source: true },
});
const schema = JSON.parse(readFileSync("schema.json"));
const validate = ajv.compile(schema);
writeFileSync("validate.cjs", standalone(ajv, validate));
