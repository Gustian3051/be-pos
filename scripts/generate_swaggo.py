#!/usr/bin/env python3
"""Generate Swaggo artifacts and route annotations from docs/openapi.yaml."""

from __future__ import annotations

import json
import re
from pathlib import Path

import yaml


ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "docs" / "openapi.yaml"
HTTP_METHODS = {"get", "post", "put", "patch", "delete"}


def resolve_ref(document: dict, value: dict) -> dict:
    if not isinstance(value, dict) or "$ref" not in value:
        return value
    node = document
    for part in value["$ref"].removeprefix("#/").split("/"):
        node = node[part]
    return node


def swagger_parameter(document: dict, parameter: dict) -> dict:
    parameter = resolve_ref(document, parameter)
    schema = parameter.get("schema", {})
    result = {
        "name": parameter["name"],
        "in": parameter["in"],
        "required": parameter.get("required", parameter["in"] == "path"),
        "type": schema.get("type", "string"),
    }
    if "format" in schema:
        result["format"] = schema["format"]
    if "enum" in schema:
        result["enum"] = schema["enum"]
    if parameter.get("description"):
        result["description"] = parameter["description"]
    return result


def request_schema_name(document: dict, operation: dict) -> str:
    request_body = resolve_ref(document, operation["requestBody"])
    schema = request_body.get("content", {}).get("application/json", {}).get("schema", {})
    if "$ref" in schema:
        return schema["$ref"].rsplit("/", 1)[-1]
    return "GenericRequest"


def convert(document: dict) -> dict:
    paths = {}
    for path, path_item in document["paths"].items():
        target = {}
        for method, operation in path_item.items():
            if method not in HTTP_METHODS:
                continue
            converted = {
                "tags": operation.get("tags", []),
                "summary": operation.get("summary", ""),
                "produces": ["application/json"],
                "responses": {},
            }
            if operation.get("security") == []:
                converted["security"] = []
            parameters = [swagger_parameter(document, item) for item in operation.get("parameters", [])]
            if "requestBody" in operation:
                request_type = request_schema_name(document, operation)
                parameters.append({
                    "name": "request",
                    "in": "body",
                    "required": True,
                    "description": "Payload JSON sesuai endpoint",
                    "schema": {"$ref": f"#/definitions/{request_type}"},
                })
                converted["consumes"] = ["application/json"]
            if parameters:
                converted["parameters"] = parameters
            for status, response in operation.get("responses", {}).items():
                response = resolve_ref(document, response)
                item = {"description": response.get("description", "Respons API")}
                if str(status) != "204" and "text/csv" not in response.get("content", {}):
                    item["schema"] = {"$ref": "#/definitions/Envelope"}
                converted["responses"][str(status)] = item
            target[method] = converted
        paths[path] = target

    return {
        "swagger": "2.0",
        "info": document["info"],
        "host": "localhost:8080",
        "basePath": "/api/v1",
        "schemes": ["http", "https"],
        "consumes": ["application/json"],
        "produces": ["application/json"],
        "securityDefinitions": {
            "BearerAuth": {
                "type": "apiKey",
                "name": "Authorization",
                "in": "header",
                "description": "Bearer access token. Contoh: Bearer eyJhbGci...",
            }
        },
        "security": [{"BearerAuth": []}],
        "tags": document.get("tags", []),
        "paths": paths,
        "definitions": {
            "APIError": {
                "type": "object",
                "properties": {
                    "code": {"type": "string"},
                    "message": {"type": "string"},
                    "details": {"type": "object", "additionalProperties": True},
                },
            },
            "Envelope": {
                "type": "object",
                "properties": {
                    "data": {"type": "object", "additionalProperties": True},
                    "error": {"$ref": "#/definitions/APIError"},
                    "meta": {"type": "object", "additionalProperties": True},
                    "request_id": {"type": "string"},
                },
            },
            "GenericRequest": {
                "type": "object",
                "description": "Struktur payload spesifik dijelaskan pada docs/openapi.yaml dan contoh endpoint.",
                "additionalProperties": True,
            },
            **document.get("components", {}).get("schemas", {}),
        },
    }


def function_name(method: str, path: str) -> str:
    pieces = [method.title()] + [p.title() for p in re.split(r"[^a-zA-Z0-9]+", path) if p]
    return "".join(pieces)


def annotations(document: dict) -> str:
    lines = [
        "// Code generated by scripts/generate_swaggo.py; DO NOT EDIT.",
        "package swaggerdocs",
        "",
        "// APIError mendeskripsikan kesalahan API standar.",
        "type APIError struct {",
        '\tCode string `json:"code"`',
        '\tMessage string `json:"message"`',
        '\tDetails map[string]interface{} `json:"details,omitempty"`',
        "}",
        "",
        "// Envelope adalah respons standar seluruh API JSON.",
        "type Envelope struct {",
        '\tData map[string]interface{} `json:"data,omitempty"`',
        '\tError *APIError `json:"error,omitempty"`',
        '\tMeta map[string]interface{} `json:"meta,omitempty"`',
        '\tRequestID string `json:"request_id,omitempty"`',
        "}",
        "",
        "// GenericRequest mewakili payload JSON khusus setiap endpoint.",
        "type GenericRequest struct {",
        '\tPayload map[string]interface{} `json:"payload,omitempty"`',
        "}",
        "",
        "// RegisterRequest mendaftarkan toko dan akun pemilik baru.",
        "type RegisterRequest struct {",
        '\tStoreName string `json:"store_name"`',
        '\tBusinessType string `json:"business_type"`',
        '\tUsername string `json:"username"`',
        '\tFullName string `json:"full_name"`',
        '\tPassword string `json:"password"`',
        "}",
        "",
        "// LoginRequest masuk tanpa meminta identitas toko dari pengguna.",
        "type LoginRequest struct {",
        '\tUsername string `json:"username"`',
        '\tPassword string `json:"password"`',
        '\tDeviceCode string `json:"device_code"`',
        '\tDeviceName string `json:"device_name"`',
        '\tDeviceFingerprint string `json:"device_fingerprint"`',
        "}",
        "",
    ]
    used = set()
    for path, path_item in document["paths"].items():
        for method, operation in path_item.items():
            if method not in HTTP_METHODS:
                continue
            name = function_name(method, path)
            while name in used:
                name += "Route"
            used.add(name)
            lines.extend([
                f"// {name} godoc",
                f"// @Summary {operation.get('summary', name)}",
                f"// @Tags {operation.get('tags', ['General'])[0]}",
                "// @Produce json",
            ])
            if operation.get("security") != []:
                lines.append("// @Security BearerAuth")
            for item in operation.get("parameters", []):
                parameter = resolve_ref(document, item)
                location = parameter["in"]
                schema = parameter.get("schema", {})
                data_type = schema.get("type", "string")
                required = str(parameter.get("required", location == "path")).lower()
                lines.append(f'// @Param {parameter["name"]} {location} {data_type} {required} "{parameter.get("description", parameter["name"])}"')
            if "requestBody" in operation:
                request_type = request_schema_name(document, operation)
                lines.extend(["// @Accept json", f'// @Param request body {request_type} true "Payload JSON"'])
            for status in operation.get("responses", {}):
                if str(status) == "204":
                    lines.append("// @Success 204")
                else:
                    label = "Success" if str(status).startswith("2") else "Failure"
                    lines.append(f"// @{label} {status} {{object}} Envelope")
            lines.extend([f"// @Router {path} [{method}]", f"func {name}() {{}}", ""])
    return "\n".join(lines)


def docs_go(spec: dict) -> str:
    payload = json.dumps(spec, ensure_ascii=False, separators=(",", ":"))
    return f'''// Package docs Code generated by scripts/generate_swaggo.py; DO NOT EDIT.
package docs

import "github.com/swaggo/swag"

const docTemplate = `{payload}`

// SwaggerInfo menyimpan metadata dokumentasi yang dilayani oleh Swagger UI.
var SwaggerInfo = &swag.Spec{{
\tVersion:          "1.0.0",
\tHost:             "localhost:8080",
\tBasePath:         "/api/v1",
\tSchemes:          []string{{"http", "https"}},
\tTitle:            "WarungKasir Backend API",
\tDescription:      "API backend POS multi-usaha offline-first.",
\tInfoInstanceName: "swagger",
\tSwaggerTemplate:  docTemplate,
\tLeftDelim:        "{{{{",
\tRightDelim:       "}}}}",
}}

func init() {{
\tswag.Register(SwaggerInfo.InstanceName(), SwaggerInfo)
}}
'''


def main() -> None:
    document = yaml.safe_load(SOURCE.read_text(encoding="utf-8"))
    spec = convert(document)
    (ROOT / "docs" / "swagger.json").write_text(json.dumps(spec, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    (ROOT / "docs" / "swagger.yaml").write_text(yaml.safe_dump(spec, allow_unicode=True, sort_keys=False), encoding="utf-8")
    (ROOT / "docs" / "docs.go").write_text(docs_go(spec), encoding="utf-8")
    target = ROOT / "internal" / "swaggerdocs"
    target.mkdir(parents=True, exist_ok=True)
    (target / "annotations.go").write_text(annotations(document), encoding="utf-8")
    print(f"Generated Swaggo documentation for {len(spec['paths'])} paths")


if __name__ == "__main__":
    main()
