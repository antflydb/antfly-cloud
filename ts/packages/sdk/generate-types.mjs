import { writeFile } from "node:fs/promises";
import openapiTS, { astToString, COMMENT_HEADER } from "openapi-typescript";
import ts from "typescript";

const schema = new URL("../../../openapi.yaml", import.meta.url);
const types = await openapiTS(schema, {
  transform(node) {
    if (node.type === "string" && node.format === "binary") {
      return ts.factory.createTypeReferenceNode("Uint8Array", [
        ts.factory.createTypeReferenceNode("ArrayBuffer"),
      ]);
    }
  },
});
await writeFile(new URL("./src/types.ts", import.meta.url), COMMENT_HEADER + astToString(types));
