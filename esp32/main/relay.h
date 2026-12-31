#pragma once

#include <stdbool.h>
#include <stdint.h>
#include "esp_err.h"
#include "esp_http_server.h"
#include "esp_http_client.h"

#define RELAY_PORTAL_IP "192.168.4.1"

typedef struct {
    uint32_t version;
    char ssid[33];
    char wifi_password[64];
    char origin[261];
    char upstream_token[161];
    char relay_key[65];
} relay_config_t;

extern relay_config_t relay_config;
bool relay_online(void);
bool relay_config_valid(const relay_config_t *config);
esp_err_t relay_config_save(const relay_config_t *config);
void relay_request_reboot(void);
void relay_start_portal(bool setup);
void relay_heartbeat_task(void *arg);
void relay_discovery_task(void *arg);
esp_http_client_handle_t relay_upstream_open(const char *path, esp_http_client_method_t method,
                                            const char *content_type, const char *request_id,
                                            int length);
esp_err_t relay_forward_response(httpd_req_t *req, esp_http_client_handle_t client,
                                const char *request_id);
esp_err_t relay_do_ota(void);
int relay_heartbeat_code(void);
