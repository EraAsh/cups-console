include $(TOPDIR)/rules.mk
PKG_NAME:=cups-console-lite
PKG_VERSION:=1.0.0
PKG_RELEASE:=3
include $(INCLUDE_DIR)/package.mk

define Package/cups-console-lite
  SECTION:=utils
  CATEGORY:=Utilities
  TITLE:=CUPS lightweight console
  DEPENDS:=+curl +luci-compat
endef

define Package/cups-console-lite/conffiles
/etc/config/cups-console
endef

bin_x86_64:=amd64
bin_aarch64:=arm64
bin_arm:=armv7
bin_mipsel:=mipsle

define Build/Prepare
	mkdir -p $(PKG_BUILD_DIR)
endef

define Build/Compile
	test -n "$(bin_$(ARCH))" && test -s $(CURDIR)/files/cups-console-$(bin_$(ARCH))
endef

define Package/cups-console-lite/install
	$(CP) $(CURDIR)/root/* $(1)/
	$(INSTALL_DIR) $(1)/usr/sbin $(1)/usr/lib/lua/luci
	$(INSTALL_BIN) $(CURDIR)/files/cups-console-$(bin_$(ARCH)) $(1)/usr/sbin/cups-console-lite
	$(CP) $(CURDIR)/luci/luasrc/* $(1)/usr/lib/lua/luci/
	chmod 600 $(1)/etc/config/cups-console
endef
$(eval $(call BuildPackage,cups-console-lite))
