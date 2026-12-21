#
# This is free software, licensed under the MIT License.
#

include $(TOPDIR)/rules.mk

PKG_NAME:=alien-stty
PKG_VERSION:=2026.12.21
PKG_RELEASE:=1

PKG_LICENSE:=MIT
PKG_MAINTAINER:=DSGM-GMSD

include $(INCLUDE_DIR)/package.mk

define Package/alien-stty
  SECTION:=utils
  CATEGORY:=Utilities
  TITLE:=Minimal raw-mode tty helper for alien-screen
endef

define Package/alien-stty/description
Small static helper that sets a tty (for example /dev/ttyACM0) to raw mode
at 115200 baud. Used by alien-screen when coreutils-stty is not available.
endef

define Build/Prepare
	mkdir -p $(PKG_BUILD_DIR)
endef

define Build/Compile
	$(TARGET_CC) $(TARGET_CFLAGS) $(TARGET_CPPFLAGS) $(TARGET_LDFLAGS) \
		-o $(PKG_BUILD_DIR)/alien-stty $(CURDIR)/src/alien-stty.c
endef

define Package/alien-stty/install
	$(INSTALL_DIR) $(1)/usr/sbin
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/alien-stty $(1)/usr/sbin/alien-stty
endef

$(eval $(call BuildPackage,alien-stty))
