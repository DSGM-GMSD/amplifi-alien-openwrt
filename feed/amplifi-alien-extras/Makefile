#
# This is free software, licensed under the MIT License.
#

include $(TOPDIR)/rules.mk

PKG_NAME:=amplifi-alien-extras
PKG_VERSION:=2026.12.21
PKG_RELEASE:=2

PKG_LICENSE:=MIT
PKG_MAINTAINER:=DSGM-GMSD

include $(INCLUDE_DIR)/package.mk

define Package/amplifi-alien-extras
  SECTION:=utils
  CATEGORY:=Utilities
  TITLE:=AmpliFi Alien community extras (screen and fan)
  DEPENDS:=+alien-screen +alien-fan
  PKGARCH:=all
endef

define Package/amplifi-alien-extras/description
Meta package for the AmpliFi Alien community extras: LCD screen daemon
(alien-screen, alien-stty) and LM63 fan curve (alien-fan).
endef

define Build/Compile
endef

define Package/amplifi-alien-extras/install
	true
endef

$(eval $(call BuildPackage,amplifi-alien-extras))
