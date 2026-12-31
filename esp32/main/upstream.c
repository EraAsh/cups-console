#include "relay.h"
#include "protocol.h"

#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include "cJSON.h"
#include "esp_app_desc.h"
#include "esp_crt_bundle.h"
#include "esp_log.h"
#include "esp_netif.h"
#include "esp_ota_ops.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "mdns.h"
#include "sdkconfig.h"

#define REQUEST_TIMEOUT_MS 8000
#define RESPONSE_TIMEOUT_US 15000000LL

static const char *TAG = "upstream";
static atomic_int heartbeat_code;

int relay_heartbeat_code(void) { return atomic_load(&heartbeat_code); }

static bool upstream_ready(void)
{
    if (!relay_online()) return false;
    // X.509 validity checks require a set wall clock. Never skip verification.
    return strncmp(relay_config.origin, "https://", 8) || time(NULL) >= 1704067200;
}

static bool make_url(char *url, size_t cap, const char *path)
{
    int n = snprintf(url, cap, "%s%s", relay_config.origin, path);
    return n >= 0 && (size_t)n < cap;
}

esp_http_client_handle_t relay_upstream_open(const char *path, esp_http_client_method_t method,
                                            const char *content_type, const char *request_id,
                                            int length)
{
    char url[768];
    if (!upstream_ready() || !make_url(url, sizeof(url), path)) return NULL;
    esp_http_client_config_t cfg = {
        .url = url,
        .method = method,
        .timeout_ms = REQUEST_TIMEOUT_MS,
        .crt_bundle_attach = esp_crt_bundle_attach,
        .disable_auto_redirect = true,
    };
    esp_http_client_handle_t client = esp_http_client_init(&cfg);
    if (!client) return NULL;
    char auth[sizeof(relay_config.upstream_token) + 7];
    snprintf(auth, sizeof(auth), "Bearer %s", relay_config.upstream_token);
    if (esp_http_client_set_header(client, "Authorization", auth) == ESP_OK &&
        esp_http_client_set_header(client, "Accept", "application/json") == ESP_OK &&
        esp_http_client_set_header(client, "Connection", "close") == ESP_OK &&
        (!content_type || esp_http_client_set_header(client, "Content-Type", content_type) == ESP_OK) &&
        (!request_id || esp_http_client_set_header(client, "X-Request-ID", request_id) == ESP_OK) &&
        esp_http_client_open(client, length) == ESP_OK) return client;
    esp_http_client_cleanup(client);
    return NULL;
}

static const char *status_line(int code)
{
    switch (code) {
    case 200: return "200 OK";
    case 201: return "201 Created";
    case 202: return "202 Accepted";
    case 204: return "204 No Content";
    case 400: return "400 Bad Request";
    case 401: return "401 Unauthorized";
    case 403: return "403 Forbidden";
    case 404: return "404 Not Found";
    case 409: return "409 Conflict";
    case 413: return "413 Payload Too Large";
    case 415: return "415 Unsupported Media Type";
    case 422: return "422 Unprocessable Content";
    case 429: return "429 Too Many Requests";
    case 500: return "500 Internal Server Error";
    case 503: return "503 Service Unavailable";
    default: return NULL;
    }
}

static int read_response(esp_http_client_handle_t client, char *body, size_t limit)
{
    const int64_t deadline = esp_timer_get_time() + RESPONSE_TIMEOUT_US;
    int64_t len = esp_http_client_fetch_headers(client);
    if (len < 0 || len > (int64_t)limit) return -1;
    if (!esp_http_client_is_chunked_response(client) && len == 0) {
        // This API uses Content-Length or chunked framing. Also allow an empty response.
        return esp_http_client_is_complete_data_received(client) ? 0 : -1;
    }
    size_t total = 0;
    // Fetching headers may already have parsed and buffered the entire body.
    do {
        if (esp_timer_get_time() >= deadline || total == limit + 1) return -1;
        size_t available = limit + 1 - total;
        int n = esp_http_client_read(client, body + total, available < 1024 ? available : 1024);
        if (n < 0 || (n == 0 && !esp_http_client_is_complete_data_received(client))) return -1;
        total += n;
        if (n == 0) break;
    } while (true);
    return total <= limit ? (int)total : -1;
}

esp_err_t relay_forward_response(httpd_req_t *req, esp_http_client_handle_t client,
                                const char *request_id)
{
    if (request_id) httpd_resp_set_hdr(req, "X-Request-ID", request_id);
    char *body = malloc(CUPS_MAX_RESPONSE + 1);
    int n = body ? read_response(client, body, CUPS_MAX_RESPONSE) : -1;
    const char *status = n < 0 ? NULL : status_line(esp_http_client_get_status_code(client));
    esp_err_t err;
    if (!status) {
        httpd_resp_set_status(req, "502 Bad Gateway");
        err = httpd_resp_sendstr(req, request_id ?
            "Invalid or incomplete upstream response; submission outcome unknown. Do not retry blindly." :
            "Invalid or incomplete upstream response.");
    } else {
        httpd_resp_set_status(req, status);
        // Treat upstream content as data, never executable HTML on the relay origin.
        httpd_resp_set_type(req, "application/json");
        httpd_resp_set_hdr(req, "X-Content-Type-Options", "nosniff");
        err = httpd_resp_send(req, body, n);
    }
    free(body);
    return err;
}

void relay_heartbeat_task(void *arg)
{
    (void)arg;
    while (true) {
        int code = 0;
        cJSON *msg = cJSON_CreateObject();
        if (msg) {
            cJSON_AddStringToObject(msg, "firmware_version", esp_app_get_description()->version);
            esp_netif_t *sta = esp_netif_get_handle_from_ifkey("WIFI_STA_DEF");
            esp_netif_ip_info_t ip;
            if (relay_online() && sta && esp_netif_get_ip_info(sta, &ip) == ESP_OK) {
                char address[16];
                snprintf(address, sizeof(address), IPSTR, IP2STR(&ip.ip));
                cJSON_AddStringToObject(msg, "ip", address);
            }
        }
        char *body = msg ? cJSON_PrintUnformatted(msg) : NULL;
        cJSON_Delete(msg);
        if (body) {
            int size = strlen(body);
            esp_http_client_handle_t client = relay_upstream_open(CUPS_API "/heartbeat", HTTP_METHOD_POST,
                                                                 "application/json", NULL, size);
            if (client) {
                if (esp_http_client_write(client, body, size) == size && esp_http_client_fetch_headers(client) >= 0) {
                    code = esp_http_client_get_status_code(client);
                }
                esp_http_client_cleanup(client);
            }
            free(body);
        }
        atomic_store(&heartbeat_code, code);
        vTaskDelay(pdMS_TO_TICKS(code ? 30000 : 5000));
    }
}

void relay_discovery_task(void *arg)
{
    (void)arg;
    if (mdns_init() != ESP_OK) {
        ESP_LOGW(TAG, "mDNS init failed");
        vTaskDelete(NULL);
        return;
    }
    while (true) {
        if (relay_online()) {
            mdns_result_t *results = NULL;
            if (mdns_query_ptr(CONFIG_CUPS_MDNS_SERVICE, "_tcp", 2500, 4, &results) == ESP_OK) {
                for (const mdns_result_t *r = results; r; r = r->next) {
                    ESP_LOGI(TAG, "Untrusted discovery: %s.local:%u", r->hostname ? r->hostname : "(unknown)", r->port);
                }
            }
            if (results) mdns_query_results_free(results);
        }
        vTaskDelay(pdMS_TO_TICKS(60000));
    }
}

#if defined(CONFIG_SECURE_BOOT) || defined(CONFIG_SECURE_SIGNED_ON_UPDATE_NO_SECURE_BOOT)
static esp_err_t write_ota_image(esp_http_client_handle_t client, const esp_partition_t *slot)
{
    int64_t len = esp_http_client_fetch_headers(client);
    if (len <= 0 || len > slot->size || esp_http_client_is_chunked_response(client) ||
        esp_http_client_get_status_code(client) != 200) return ESP_FAIL;

    char *buffer = malloc(4096);
    if (!buffer) return ESP_ERR_NO_MEM;
    esp_ota_handle_t handle;
    esp_err_t err = esp_ota_begin(slot, (size_t)len, &handle);
    if (err != ESP_OK) {
        free(buffer);
        return err;
    }
    int64_t deadline = esp_timer_get_time() + 120000000LL;
    while (len > 0 && esp_timer_get_time() < deadline) {
        int n = esp_http_client_read(client, buffer, len < 4096 ? (int)len : 4096);
        if (n <= 0) break;
        err = esp_ota_write(handle, buffer, n);
        if (err != ESP_OK) break;
        len -= n;
    }
    free(buffer);
    if (err != ESP_OK || len || !esp_http_client_is_complete_data_received(client)) {
        esp_ota_abort(handle);
        return err == ESP_OK ? ESP_FAIL : err;
    }
    // ESP-IDF validates the image, including its configured signature, before activation.
    err = esp_ota_end(handle);
    return err == ESP_OK ? esp_ota_set_boot_partition(slot) : err;
}
#endif

esp_err_t relay_do_ota(void)
{
#if defined(CONFIG_SECURE_BOOT) || defined(CONFIG_SECURE_SIGNED_ON_UPDATE_NO_SECURE_BOOT)
    const char *path = CONFIG_CUPS_OTA_PATH;
    char url[768];
    // Do not follow redirects or send credentials to the firmware download path.
    if (*path != '/' || path[1] == '/' || strpbrk(path, "?#\\\r\n") ||
        strncmp(relay_config.origin, "https://", 8) || !upstream_ready() ||
        !make_url(url, sizeof(url), path)) return ESP_ERR_INVALID_STATE;
    const esp_http_client_config_t cfg = {
        .url = url,
        .crt_bundle_attach = esp_crt_bundle_attach,
        .timeout_ms = REQUEST_TIMEOUT_MS,
        .disable_auto_redirect = true,
    };
    const esp_partition_t *slot = esp_ota_get_next_update_partition(NULL);
    if (!slot) return ESP_ERR_NOT_FOUND;
    esp_http_client_handle_t client = esp_http_client_init(&cfg);
    if (!client) return ESP_ERR_NO_MEM;
    esp_err_t err = esp_http_client_open(client, 0);
    if (err == ESP_OK) err = write_ota_image(client, slot);
    esp_http_client_cleanup(client);
    return err;
#else
    return ESP_ERR_NOT_SUPPORTED;
#endif
}
