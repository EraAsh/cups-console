#pragma once
#include <stdbool.h>
#include <stddef.h>

#define CUPS_API "/api/v1/esp32"
#define CUPS_MAX_UPLOAD (8u * 1024u * 1024u)
#define CUPS_MAX_PRINTER 127
#define CUPS_MAX_JOB_ID 64
#define CUPS_MAX_RESPONSE (16u * 1024u)

bool cups_body_size(size_t length);
bool cups_format(const char *format);
bool cups_job_path(char *out, size_t cap, const char *printer, const char *format);
bool cups_query_value(const char *query, const char *key, char *out, size_t cap);
void cups_hex_id(const unsigned char random[16], char out[33]);
bool cups_job_id(const char *id);
bool cups_token(const char *token);
bool cups_origin(const char *origin, bool allow_http);
