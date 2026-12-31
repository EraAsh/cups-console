#include "relay.h"
#include "protocol.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "esp_random.h"
#include "esp_timer.h"

#define LOCAL_API "/relay"
#define SETUP_LIMIT 2048
#define UPLOAD_BUDGET_US 120000000LL
#define COPY_CHUNK 4096

extern const char portal_start[] asm("_binary_portal_html_start");
static bool setup_mode;

static esp_err_t reply(httpd_req_t *req, const char *status, const char *message, bool close)
{
    httpd_resp_set_status(req, status);
    httpd_resp_set_type(req, "text/plain; charset=utf-8");
    if (close) httpd_resp_set_hdr(req, "Connection", "close");
    esp_err_t err = httpd_resp_sendstr(req, message);
    return close ? ESP_FAIL : err; // Don't let httpd drain a rejected or interrupted upload.
}

static bool header_is(httpd_req_t *req, const char *header, const char *expected)
{
    char value[96];
    return httpd_req_get_hdr_value_str(req, header, value, sizeof(value)) == ESP_OK &&
           !strcmp(value, expected);
}

static bool authorized(httpd_req_t *req)
{
    char given[sizeof(relay_config.relay_key) + 7];
    if (httpd_req_get_hdr_value_str(req, "Authorization", given, sizeof(given)) != ESP_OK ||
        strncmp(given, "Bearer ", 7)) return false;
    const char *key = relay_config.relay_key;
    size_t len = strlen(key);
    if (strlen(given + 7) != len) return false;
    volatile unsigned diff = 0;
    for (size_t i = 0; i < len; i++) diff |= (unsigned char)given[i + 7] ^ (unsigned char)key[i];
    return diff == 0;
}

static esp_err_t home(httpd_req_t *req)
{
    if (setup_mode && !header_is(req, "Host", RELAY_PORTAL_IP)) {
        return reply(req, "400 Bad Request", "Open http://" RELAY_PORTAL_IP "/ directly.", true);
    }
    httpd_resp_set_hdr(req, "Cache-Control", "no-store");
    httpd_resp_set_hdr(req, "X-Content-Type-Options", "nosniff");
    httpd_resp_set_hdr(req, "Content-Security-Policy",
        "default-src 'none'; script-src 'unsafe-inline'; connect-src 'self'; "
        "frame-ancestors 'none'; base-uri 'none'; form-action 'none'");
    if (setup_mode) {
        httpd_resp_set_type(req, "text/html; charset=utf-8");
        return httpd_resp_sendstr(req, portal_start);
    }
    httpd_resp_set_type(req, "text/plain; charset=utf-8");
    return httpd_resp_sendstr(req, "CUPS relay. Use the authenticated /relay API.");
}

static esp_err_t configure(httpd_req_t *req)
{
    static bool saved;
    if (!header_is(req, "Host", RELAY_PORTAL_IP) || !header_is(req, "X-CUPS-Setup", "1")) {
        return reply(req, "403 Forbidden", "Use the local setup page.", true);
    }
    if (saved) return reply(req, "409 Conflict", "Already saved; reboot pending.", true);
    if (!req->content_len || req->content_len > SETUP_LIMIT) {
        return reply(req, "413 Payload Too Large", "Invalid configuration length.", true);
    }
    char *body = malloc(req->content_len + 1);
    if (!body) return reply(req, "503 Service Unavailable", "Out of memory.", true);
    const int64_t deadline = esp_timer_get_time() + 10000000LL;
    size_t total = 0;
    while (total < req->content_len && esp_timer_get_time() < deadline) {
        int n = httpd_req_recv(req, body + total, req->content_len - total);
        if (n <= 0) break;
        total += n;
    }
    if (total != req->content_len) {
        free(body);
        return reply(req, "408 Request Timeout", "Incomplete configuration.", true);
    }
    body[total] = 0;
    relay_config_t cfg = {0};
    bool valid = strlen(body) == total &&
        cups_query_value(body, "ssid", cfg.ssid, sizeof(cfg.ssid)) &&
        cups_query_value(body, "wifi_password", cfg.wifi_password, sizeof(cfg.wifi_password)) &&
        cups_query_value(body, "origin", cfg.origin, sizeof(cfg.origin)) &&
        cups_query_value(body, "upstream_token", cfg.upstream_token, sizeof(cfg.upstream_token)) &&
        cups_query_value(body, "relay_key", cfg.relay_key, sizeof(cfg.relay_key)) &&
        relay_config_valid(&cfg);
    free(body);
    if (!valid) return reply(req, "400 Bad Request", "Invalid settings. Check lengths, URL, token and relay key.", false);
    if (relay_config_save(&cfg) != ESP_OK) {
        return reply(req, "500 Internal Server Error", "Could not persist configuration.", false);
    }
    saved = true;
    esp_err_t err = reply(req, "200 OK", "Saved. Device will restart in station mode.", false);
    relay_request_reboot();
    return err;
}

static esp_err_t get_upstream(httpd_req_t *req, const char *path)
{
    esp_http_client_handle_t client = relay_upstream_open(path, HTTP_METHOD_GET, NULL, NULL, 0);
    if (!client) return reply(req, "503 Service Unavailable", "Upstream unavailable (Wi-Fi, clock or TLS).", false);
    esp_err_t err = relay_forward_response(req, client, NULL);
    esp_http_client_cleanup(client);
    return err;
}

static bool transfer_upload(httpd_req_t *req, esp_http_client_handle_t client, char *buffer)
{
    const int64_t deadline = esp_timer_get_time() + UPLOAD_BUDGET_US;
    size_t remaining = req->content_len;
    while (remaining) {
        if (esp_timer_get_time() >= deadline) return false;
        size_t count = remaining < COPY_CHUNK ? remaining : COPY_CHUNK;
        int n = httpd_req_recv(req, buffer, count);
        if (n <= 0) return false;
        for (int sent = 0; sent < n;) {
            if (esp_timer_get_time() >= deadline) return false;
            int written = esp_http_client_write(client, buffer + sent, n - sent);
            if (written <= 0) return false;
            sent += written;
        }
        remaining -= n;
    }
    return true;
}

static esp_err_t post_job(httpd_req_t *req)
{
    if (!req->content_len) return reply(req, "411 Length Required", "Send a nonempty raw body with Content-Length.", true);
    if (!cups_body_size(req->content_len)) return reply(req, "413 Payload Too Large", "Maximum body size is 8 MiB.", true);
    char query[512], printer[CUPS_MAX_PRINTER + 1], format[4], path[448];
    if (httpd_req_get_url_query_str(req, query, sizeof(query)) != ESP_OK ||
        !cups_query_value(query, "printer", printer, sizeof(printer)) ||
        !cups_query_value(query, "format", format, sizeof(format)) ||
        !cups_job_path(path, sizeof(path), printer, format)) {
        return reply(req, "400 Bad Request", "Require printer and format=pdf|png|jpg|txt.", true);
    }
    if (!relay_online()) return reply(req, "503 Service Unavailable", "Wi-Fi offline; nothing submitted.", true);
    char *buffer = malloc(COPY_CHUNK);
    if (!buffer) return reply(req, "503 Service Unavailable", "Out of memory; nothing submitted.", true);
    unsigned char random[16];
    char id[33];
    esp_fill_random(random, sizeof(random));
    cups_hex_id(random, id);
    esp_http_client_handle_t client = relay_upstream_open(path, HTTP_METHOD_POST, "application/octet-stream",
                                                        id, (int)req->content_len);
    bool sent = client && transfer_upload(req, client, buffer);
    free(buffer);
    esp_err_t err;
    if (sent) {
        err = relay_forward_response(req, client, id);
    } else {
        httpd_resp_set_hdr(req, "X-Request-ID", id);
        err = reply(req, "502 Bad Gateway", "Submission not confirmed. Do not retry blindly.", true);
    }
    if (client) esp_http_client_cleanup(client);
    return err;
}

static esp_err_t api(httpd_req_t *req)
{
    if (!authorized(req)) return reply(req, "401 Unauthorized", "Invalid local relay key.", true);
    httpd_resp_set_hdr(req, "Cache-Control", "no-store");
    if (req->method == HTTP_POST) {
        if (!strncmp(req->uri, LOCAL_API "/jobs?", sizeof(LOCAL_API "/jobs?") - 1) ||
            !strcmp(req->uri, LOCAL_API "/jobs")) return post_job(req);
        if (!strcmp(req->uri, LOCAL_API "/ota") && req->content_len == 0) {
            esp_err_t result = relay_do_ota();
            if (result == ESP_ERR_NOT_SUPPORTED || result == ESP_ERR_INVALID_STATE) {
                return reply(req, "503 Service Unavailable", "Verified OTA disabled or unavailable.", false);
            }
            if (result != ESP_OK) return reply(req, "502 Bad Gateway", "OTA verification/download failed.", false);
            esp_err_t err = reply(req, "200 OK", "Update verified. Rebooting.", false);
            relay_request_reboot();
            return err;
        }
    } else if (req->method == HTTP_GET && !req->content_len) {
        if (!strcmp(req->uri, LOCAL_API "/printers")) return get_upstream(req, CUPS_API "/printers");
        if (!strcmp(req->uri, LOCAL_API "/status")) {
            char json[96];
            snprintf(json, sizeof(json), "{\"wifi_online\":%s,\"heartbeat_http_status\":%d}",
                     relay_online() ? "true" : "false", relay_heartbeat_code());
            httpd_resp_set_type(req, "application/json");
            return httpd_resp_sendstr(req, json);
        }
        const char prefix[] = LOCAL_API "/jobs/";
        if (!strncmp(req->uri, prefix, sizeof(prefix) - 1)) {
            const char *id = req->uri + sizeof(prefix) - 1;
            if (!cups_job_id(id)) return reply(req, "400 Bad Request", "Invalid job ID.", false);
            char path[sizeof(CUPS_API "/jobs/") + CUPS_MAX_JOB_ID];
            snprintf(path, sizeof(path), CUPS_API "/jobs/%s", id);
            return get_upstream(req, path);
        }
    }
    return reply(req, "404 Not Found", "Unknown relay endpoint.", true);
}

void relay_start_portal(bool setup)
{
    setup_mode = setup;
    httpd_config_t cfg = HTTPD_DEFAULT_CONFIG();
    cfg.stack_size = 10240;
    cfg.max_open_sockets = 3;
    cfg.recv_wait_timeout = 5;
    cfg.send_wait_timeout = 5;
    cfg.lru_purge_enable = true;
    cfg.uri_match_fn = httpd_uri_match_wildcard;
    httpd_handle_t server = NULL;
    const httpd_uri_t root = { .uri = "/", .method = HTTP_GET, .handler = home };
    const httpd_uri_t config = { .uri = "/configure", .method = HTTP_POST, .handler = configure };
    const httpd_uri_t get = { .uri = LOCAL_API "/*", .method = HTTP_GET, .handler = api };
    const httpd_uri_t post = { .uri = LOCAL_API "/*", .method = HTTP_POST, .handler = api };
    ESP_ERROR_CHECK(httpd_start(&server, &cfg));
    ESP_ERROR_CHECK(httpd_register_uri_handler(server, &root));
    if (setup) {
        ESP_ERROR_CHECK(httpd_register_uri_handler(server, &config));
    } else {
        ESP_ERROR_CHECK(httpd_register_uri_handler(server, &get));
        ESP_ERROR_CHECK(httpd_register_uri_handler(server, &post));
    }
}
