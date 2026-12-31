include $(TOPDIR)/rules.mk
PKG_NAME:=cups-console-lite
PKG_VERSION:=1.0.0
PKG_RELEASE:=1
PKG_LICENSE:=MIT
include $(INCLUDE_DIR)/package.mk
define Package/cups-console-lite
 DEPENDS:=@(TARGET_x86_64||TARGET_aarch64||TARGET_arm||TARGET_mipsel) +cups-client
 SECTION:=utils
 CATEGORY:=Utilities
 TITLE:=CUPS 轻量打印控制台
 PKGARCH:=all
endef
define Package/cups-console-lite/description
 Lightweight CUPS web console; optional scan via SANE.
endef
define Build/Compile
endef
define Build/Prepare
endef
ifeq ($(ARCH),x86_64)
 BIN:=cups-console-amd64
else ifeq ($(ARCH),aarch64)
 BIN:=cups-console-arm64
else ifeq ($(ARCH),arm)
 BIN:=cups-console-armv7
else ifeq ($(ARCH),mips)
 BIN:=cups-console-mipsle
endif
define Package/cups-console-lite/install
 $(CP) $(CURDIR)/files/$(BIN) $(1)/usr/sbin/cups-console-lite
 $(CP) $(CURDIR)/luci/luasrc/* $(1)/usr/lib/lua/luci/
 $(CP) $(CURDIR)/files/lite.html $(1)/www/cups-console-lite.html
endef
$(eval $(call BuildPackage,cups-console-lite))
