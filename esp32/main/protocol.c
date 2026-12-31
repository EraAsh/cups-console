#include "protocol.h"
#include <stdio.h>
#include <string.h>

static const char hex[] = "0123456789abcdef";

static bool alnum_ascii(unsigned char c)
{
    return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9');
}

static bool word(unsigned char c)
{
    return alnum_ascii(c) || c == '-' || c == '_';
}

bool cups_body_size(size_t length)
{
    return length > 0 && length <= CUPS_MAX_UPLOAD;
}

bool cups_format(const char *format)
{
    return !strcmp(format, "pdf") || !strcmp(format, "png") ||
           !strcmp(format, "jpg") || !strcmp(format, "txt");
}

bool cups_job_path(char *out, size_t cap, const char *printer, const char *format)
{
    if (!*printer || strlen(printer) > CUPS_MAX_PRINTER || !cups_format(format)) {
        return false;
    }
    char encoded[3 * CUPS_MAX_PRINTER + 1];
    char *p = encoded;
    for (const unsigned char *s = (const unsigned char *)printer; *s; s++) {
        if (*s < 32 || *s == 127) {
            return false;
        }
        if (word(*s) || *s == '.' || *s == '~') {
            *p++ = (char)*s;
        } else {
            *p++ = '%';
            *p++ = "0123456789ABCDEF"[*s >> 4];
            *p++ = "0123456789ABCDEF"[*s & 15];
        }
    }
    *p = 0;
    int n = snprintf(out, cap, CUPS_API "/jobs?printer=%s&format=%s", encoded, format);
    return n >= 0 && (size_t)n < cap;
}

static int nibble(unsigned char c)
{
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

bool cups_query_value(const char *query, const char *key, char *out, size_t cap)
{
    const size_t key_len = strlen(key);
    bool found = false;
    while (*query) {
        const char *end = query + strcspn(query, "&");
        if ((size_t)(end - query) > key_len && query[key_len] == '=' &&
            !memcmp(query, key, key_len)) {
            if (found || !cap) return false;
            found = true;
            const char *p = query + key_len + 1;
            while (p < end) {
                unsigned char c = (unsigned char)*p++;
                if (c == '+') c = ' ';
                else if (c == '%') {
                    if (end - p < 2) return false;
                    int a = nibble(p[0]), b = nibble(p[1]);
                    if (a < 0 || b < 0) return false;
                    c = (unsigned char)((a << 4) | b);
                    p += 2;
                }
                if (cap <= 1 || c < 32 || c == 127) return false;
                *out++ = (char)c;
                cap--;
            }
            *out = 0;
        }
        query = *end ? end + 1 : end;
    }
    return found;
}

void cups_hex_id(const unsigned char random[16], char out[33])
{
    for (size_t i = 0; i < 16; i++) {
        out[2*i] = hex[random[i] >> 4];
        out[2*i+1] = hex[random[i] & 15];
    }
    out[32] = 0;
}

bool cups_job_id(const char *id)
{
    if (!*id || strlen(id) > CUPS_MAX_JOB_ID) return false;
    for (; *id; id++) if (!word((unsigned char)*id)) return false;
    return true;
}

bool cups_token(const char *token)
{
    const char *dot = strchr(token, '.');
    if (!dot || dot == token || !dot[1]) return false;
    for (; *token; token++) {
        if (token != dot && !word((unsigned char)*token)) return false;
    }
    return true;
}

bool cups_origin(const char *origin, bool allow_http)
{
    const char *p;
    if (!strncmp(origin, "https://", 8)) p = origin + 8;
    else if (allow_http && !strncmp(origin, "http://", 7)) p = origin + 7;
    else return false;

    // DNS names and IPv4 only; reject userinfo, path, fragments and query.
    if (!alnum_ascii((unsigned char)*p)) return false;
    const char *label = p;
    while (alnum_ascii((unsigned char)*p) || *p == '-' || *p == '.') {
        if (*p == '.') {
            if (p == label || !alnum_ascii((unsigned char)p[-1])) return false;
            label = p + 1;
            if (!alnum_ascii((unsigned char)*label)) return false;
        }
        p++;
    }
    if (!alnum_ascii((unsigned char)p[-1])) return false;
    if (*p != ':') return !*p;
    unsigned port = 0;
    while (*++p >= '0' && *p <= '9') {
        port = port * 10 + (unsigned)(*p - '0');
        if (port > 65535) return false;
    }
    return !*p && port > 0;
}
