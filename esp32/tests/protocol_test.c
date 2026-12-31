#include <assert.h>
#include <string.h>
#include "protocol.h"

int main(void)
{
    char out[64];
    assert(cups_job_path(out, sizeof(out), "a+b &%", "pdf"));
    assert(!strcmp(out, "/api/v1/esp32/jobs?printer=a%2Bb%20%26%25&format=pdf"));
    assert(!cups_job_path(out, 24, "x", "pdf"));
    assert(!cups_job_path(out, sizeof(out), "x", "exe"));
    assert(!cups_job_path(out, sizeof(out), "", "pdf"));
    assert(cups_query_value("printer=a%2Bb+%26&format=pdf", "printer", out, sizeof(out)));
    assert(!strcmp(out, "a+b &"));
    assert(!cups_query_value("printer=a&printer=b", "printer", out, sizeof(out)));
    assert(!cups_query_value("printer=%00", "printer", out, sizeof(out)));
    assert(!cups_query_value("printer=a%", "printer", out, sizeof(out)));
    assert(!cups_query_value("printer=long", "printer", out, 4));
    unsigned char random[16] = {0, 1, 0xab, 0xff};
    char id[33];
    cups_hex_id(random, id);
    assert(!strcmp(id, "0001abff000000000000000000000000"));
    assert(cups_job_id("job-001_ab"));
    assert(!cups_job_id("../health"));
    assert(cups_token("esp32-1.abc_DEF-123"));
    assert(!cups_token("a.b\r\n"));
    assert(!cups_token("a.b.c"));
    assert(cups_origin("https://print.example:8443", false));
    assert(!cups_origin("https://print.example/path", false));
    assert(!cups_origin("https://user@print.example", false));
    assert(!cups_origin("https://host:65536", false));
    assert(!cups_origin("http://192.168.0.10:18767", false));
    assert(cups_origin("http://192.168.0.10:18767", true));
    assert(!cups_body_size(0));
    assert(cups_body_size(8u * 1024 * 1024));
    assert(!cups_body_size(8u * 1024 * 1024 + 1));
}
