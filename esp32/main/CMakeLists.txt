idf_component_register(SRCS "main.c" "protocol.c" "upstream.c" "portal.c"
                       INCLUDE_DIRS "."
                       PRIV_REQUIRES esp_wifi esp_event esp_netif nvs_flash esp_http_server
                                     esp_http_client app_update esp_app_format bootloader_support
                                     esp_timer esp_hw_support mbedtls json lwip
                       EMBED_TXTFILES "portal.html")
