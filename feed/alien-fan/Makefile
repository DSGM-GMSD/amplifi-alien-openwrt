#
# This is free software, licensed under the MIT License.
#

include $(TOPDIR)/rules.mk

PKG_NAME:=alien-fan
PKG_VERSION:=2026.12.21
PKG_RELEASE:=2

PKG_LICENSE:=MIT
PKG_MAINTAINER:=DSGM-GMSD

include $(INCLUDE_DIR)/package.mk

define Package/alien-fan
  SECTION:=utils
  CATEGORY:=Utilities
  TITLE:=LM63 hardware fan curve for AmpliFi Alien
  DEPENDS:=+kmod-hwmon-lm63
  PKGARCH:=all
endef

define Package/alien-fan/description
Programs the LM63 hardware fan lookup table with the stock Ubiquiti curve
(temp2 sensor, 1 C hysteresis, PWM 31..255).
endef

define Build/Compile
endef

define Package/alien-fan/install
	$(INSTALL_DIR) $(1)/usr/sbin $(1)/etc/init.d
	$(INSTALL_BIN) ./files/alien-fan $(1)/usr/sbin/alien-fan
	$(INSTALL_BIN) ./files/alien-fan.init $(1)/etc/init.d/alien-fan
endef

define Package/alien-fan/postinst
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] || /etc/init.d/alien-fan enable
exit 0
endef

$(eval $(call BuildPackage,alien-fan))
