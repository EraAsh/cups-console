#include "relay.h"
#include "protocol.h"

#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "bootloader_random.h"
#include "esp_event.h"
#include "esp_log.h"
#include "esp_netif.h"
#include "esp_netif_sntp.h"
#include "esp_ota_ops.h"
#include "esp_random.h"
#include "esp_system.h"
#include "esp_timer.h"
#include "esp_wifi.h"
#include "esp_wifi_default.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "nvs.h"
#include "nvs_flash.h"
#include "sdkconfig.h"

#define CFG_VERSION 1u
#define CFG_NAMESPACE "relay"
#define CFG_KEY "config"

static const char *TAG = "relay";
relay_config_t relay_config;
static atomic_bool online;
static esp_timer_handle_t reconnect_timer;
static esp_timer_handle_t reboot_timer;
static unsigned reconnect_delay_s = 1;

bool relay_online(void) { return atomic_load(&online); }

static bool bounded(const char *s, size_t cap)
{
    return memchr(s, 0, cap) != NULL;
}

bool relay_config_valid(const relay_config_t *cfg)
{
    if (!bounded(cfg->ssid, sizeof(cfg->ssid)) || !*cfg->ssid ||
        !bounded(cfg->wifi_password, sizeof(cfg->wifi_password)) ||
        !bounded(cfg->origin, sizeof(cfg->origin)) ||
        !bounded(cfg->upstream_token, sizeof(cfg->upstream_token)) ||
        !bounded(cfg->relay_key, sizeof(cfg->relay_key))) return false;
    size_t pass_len = strlen(cfg->wifi_password);
    if (pass_len && pass_len < 8) return false;
    if (strlen(cfg->relay_key) < 24 || !cups_job_id(cfg->relay_key)) return false;
#ifdef CONFIG_CUPS_ALLOW_HTTP
    const bool allow_http = true;
#else
    const bool allow_http = false;
#endif
    return cups_origin(cfg->origin, allow_http) && cups_token(cfg->upstream_token);
}

static bool config_load(void)
{
    nvs_handle_t nvs;
    esp_err_t err = nvs_open(CFG_NAMESPACE, NVS_READONLY, &nvs);
    if (err == ESP_ERR_NVS_NOT_FOUND) return false;
    ESP_ERROR_CHECK(err);
    size_t length = sizeof(relay_config);
    err = nvs_get_blob(nvs, CFG_KEY, &relay_config, &length);
    nvs_close(nvs);
    return err == ESP_OK && length == sizeof(relay_config) &&
           relay_config.version == CFG_VERSION && relay_config_valid(&relay_config);
}

esp_err_t relay_config_save(const relay_config_t *cfg)
{
    if (!relay_config_valid(cfg)) return ESP_ERR_INVALID_ARG;
    relay_config_t saved = *cfg;
    saved.version = CFG_VERSION;
    nvs_handle_t nvs;
    esp_err_t err = nvs_open(CFG_NAMESPACE, NVS_READWRITE, &nvs);
    if (err != ESP_OK) return err;
    err = nvs_set_blob(nvs, CFG_KEY, &saved, sizeof(saved));
    if (err == ESP_OK) err = nvs_commit(nvs);
    nvs_close(nvs);
    return err;
}

static void reboot(void *arg)
{
    (void)arg;
    esp_restart();
}

void relay_request_reboot(void)
{
    esp_err_t err = esp_timer_start_once(reboot_timer, 1200000);
    if (err != ESP_OK && err != ESP_ERR_INVALID_STATE) {
        ESP_LOGE(TAG, "Reboot scheduling failed; power cycle required");
    }
}

static void wifi_connect(void *arg)
{
    (void)arg;
    if (relay_online()) return;
    esp_err_t err = esp_wifi_connect();
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "Connect request failed: %s", esp_err_to_name(err));
        (void)esp_timer_start_once(reconnect_timer, 30000000);
    }
}

static void network_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    (void)arg;
    (void)data;
    if (base == WIFI_EVENT && id == WIFI_EVENT_STA_START) {
        wifi_connect(NULL);
    } else if ((base == WIFI_EVENT && id == WIFI_EVENT_STA_DISCONNECTED) ||
               (base == IP_EVENT && id == IP_EVENT_STA_LOST_IP)) {
        atomic_store(&online, false);
        // An IP loss on a still-associated station is handled by the DHCP client.
        if (base == WIFI_EVENT) {
            (void)esp_timer_start_once(reconnect_timer, reconnect_delay_s * 1000000ULL);
            if (reconnect_delay_s < 32) reconnect_delay_s *= 2;
        }
    } else if (base == IP_EVENT && id == IP_EVENT_STA_GOT_IP) {
        (void)esp_timer_stop(reconnect_timer);
        reconnect_delay_s = 1;
        atomic_store(&online, true);
        ESP_LOGI(TAG, "LAN relay: http://" IPSTR "/", IP2STR(&((ip_event_got_ip_t *)data)->ip_info.ip));
    }
}

static void wifi_init(void)
{
    ESP_ERROR_CHECK(esp_netif_init());
    ESP_ERROR_CHECK(esp_event_loop_create_default());
    wifi_init_config_t init = WIFI_INIT_CONFIG_DEFAULT();
    ESP_ERROR_CHECK(esp_wifi_init(&init));
    ESP_ERROR_CHECK(esp_wifi_set_storage(WIFI_STORAGE_RAM));
}

static void start_sta(void)
{
    esp_netif_t *sta = esp_netif_create_default_wifi_sta();
    ESP_ERROR_CHECK(sta ? ESP_OK : ESP_FAIL);
    const esp_timer_create_args_t timer = { .callback = wifi_connect, .name = "wifi-reconnect" };
    ESP_ERROR_CHECK(esp_timer_create(&timer, &reconnect_timer));
    ESP_ERROR_CHECK(esp_event_handler_register(WIFI_EVENT, ESP_EVENT_ANY_ID, network_event, NULL));
    ESP_ERROR_CHECK(esp_event_handler_register(IP_EVENT, ESP_EVENT_ANY_ID, network_event, NULL));
    wifi_config_t wifi = {0};
    memcpy(wifi.sta.ssid, relay_config.ssid, strlen(relay_config.ssid));
    memcpy(wifi.sta.password, relay_config.wifi_password, strlen(relay_config.wifi_password));
    wifi.sta.threshold.authmode = *relay_config.wifi_password ? WIFI_AUTH_WPA2_PSK : WIFI_AUTH_OPEN;
    ESP_ERROR_CHECK(esp_wifi_set_mode(WIFI_MODE_STA));
    ESP_ERROR_CHECK(esp_wifi_set_config(WIFI_IF_STA, &wifi));
    ESP_ERROR_CHECK(esp_wifi_start());
    esp_sntp_config_t ntp = ESP_NETIF_SNTP_DEFAULT_CONFIG("pool.ntp.org");
    ESP_ERROR_CHECK(esp_netif_sntp_init(&ntp));
}

static void start_ap(const char *password)
{
    esp_netif_t *ap = esp_netif_create_default_wifi_ap();
    ESP_ERROR_CHECK(ap ? ESP_OK : ESP_FAIL);
    wifi_config_t wifi = { .ap = { .channel = 1, .max_connection = 1, .authmode = WIFI_AUTH_WPA2_PSK } };
    uint8_t mac[6];
    ESP_ERROR_CHECK(esp_wifi_get_mac(WIFI_IF_AP, mac));
    wifi.ap.ssid_len = snprintf((char *)wifi.ap.ssid, sizeof(wifi.ap.ssid),
                                "CUPS-Setup-%02X%02X%02X", mac[3], mac[4], mac[5]);
    ESP_ERROR_CHECK(esp_wifi_set_mode(WIFI_MODE_AP));
    memcpy(wifi.ap.password, password, strlen(password) + 1);
    ESP_ERROR_CHECK(esp_wifi_set_config(WIFI_IF_AP, &wifi));
    ESP_ERROR_CHECK(esp_wifi_start());
    // This one-time credential is deliberately disclosed only on the local UART.
    printf("Setup SSID: %s | Wi-Fi password: %s | http://" RELAY_PORTAL_IP "/\n", wifi.ap.ssid, password);
}

static void confirm_boot(void)
{
    esp_ota_img_states_t state;
    if (esp_ota_get_state_partition(esp_ota_get_running_partition(), &state) == ESP_OK &&
        state == ESP_OTA_IMG_PENDING_VERIFY) {
        ESP_ERROR_CHECK(esp_ota_mark_app_valid_cancel_rollback());
    }
}

void app_main(void)
{
    ESP_ERROR_CHECK(nvs_flash_init()); // Do not silently erase unexpected NVS contents.
    bool configured = config_load();
    const esp_timer_create_args_t timer = { .callback = reboot, .name = "reboot" };
    ESP_ERROR_CHECK(esp_timer_create(&timer, &reboot_timer));
    char password[33];
    if (!configured) {
        unsigned char random[16];
        // The SAR entropy source must run before RF/Wi-Fi initialization.
        bootloader_random_enable();
        esp_fill_random(random, sizeof(random));
        bootloader_random_disable();
        cups_hex_id(random, password);
    }
    wifi_init();
    if (configured) {
        start_sta();
    } else {
        start_ap(password);
    }
    relay_start_portal(!configured);
    if (configured) {
        if (xTaskCreate(relay_heartbeat_task, "heartbeat", 6144, NULL, 4, NULL) != pdPASS ||
            xTaskCreate(relay_discovery_task, "discovery", 4096, NULL, 3, NULL) != pdPASS) abort();
        confirm_boot();  // Local startup health, not Wi-Fi / server availability.
    }
}
