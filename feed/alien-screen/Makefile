#
# This is free software, licensed under the MIT License.
#

include $(TOPDIR)/rules.mk

PKG_NAME:=alien-screen
PKG_VERSION:=2026.12.21
PKG_RELEASE:=1

PKG_LICENSE:=MIT
PKG_MAINTAINER:=DSGM-GMSD

include $(INCLUDE_DIR)/package.mk

define Package/alien-screen
  SECTION:=utils
  CATEGORY:=Utilities
  TITLE:=AmpliFi Alien LCD screen daemon
  DEPENDS:=+lua +kmod-usb-acm +alien-stty
  PKGARCH:=all
endef

define Package/alien-screen/description
User-space daemon for the AmpliFi Alien LCD screen, touch and LED ring
(JSON lines over /dev/ttyACM0).
endef

define Build/Compile
endef

define Package/alien-screen/install
	$(INSTALL_DIR) $(1)/usr/sbin $(1)/etc/init.d $(1)/lib/upgrade/keep.d
	$(INSTALL_BIN) ./files/alien-screen.lua $(1)/usr/sbin/alien-screen
	$(INSTALL_BIN) ./files/alien-screen.init $(1)/etc/init.d/alien-screen
	echo "/etc/config/alien-screen" > $(1)/lib/upgrade/keep.d/alien-screen
endef

define Package/alien-screen/postinst
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] || /etc/init.d/alien-screen enable
exit 0
endef

$(eval $(call BuildPackage,alien-screen))
