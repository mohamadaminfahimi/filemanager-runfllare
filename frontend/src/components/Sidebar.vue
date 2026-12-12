<template>
  <div
    v-show="isMobileActive"
    class="fb-sidebar-backdrop"
    @click="closeHovers"
  />
  <nav
    class="fb-sidebar"
    :class="{ active: isMobileActive, collapsed: sidebarCollapsed }"
  >
    <!-- Logo header — clicking the brand opens the first/default source -->
    <div class="fb-sidebar-header">
      <button
        class="fb-sidebar-brand"
        @click="toRoot"
        :aria-label="$t('files.home', 'Home')"
        :title="$t('files.home', 'Home')"
      >
        <div class="fb-sidebar-logo-chip">
          <img :src="logoURL" alt="" aria-hidden="true" />
        </div>
        <span class="fb-sidebar-wordmark">FileBrowser</span>
      </button>
      <button
        class="fb-sidebar-collapse-btn"
        @click="toggleSidebarCollapsed"
        :aria-label="$t('buttons.toggleSidebar')"
        :title="$t('buttons.toggleSidebar')"
      >
        <fb-icon name="panel-left" size="18px" />
      </button>
    </div>

    <!-- Navigation destinations -->
    <ul class="fb-sidebar-nav" v-if="isLoggedIn" role="list">
      <!-- Sources section: label + "+" for admins (only when expanded) -->
      <li
        v-if="!sidebarCollapsed && (sourceList.length > 1 || isAdmin)"
        class="fb-nav-section-header"
      >
        <span class="fb-nav-section-label">{{
          $t("sidebar.sources", "Sources")
        }}</span>
        <button
          v-if="isAdmin"
          class="fb-nav-section-add"
          @click.stop="openAddSource"
          :title="$t('sidebar.addSource', 'Add source')"
        >
          <fb-icon name="plus" size="14px" />
        </button>
      </li>

      <!-- Flat source list -->
      <li v-for="src in sourceList" :key="src.id">
        <button
          class="fb-nav-item"
          :class="{ 'is-active': isActiveSource(src.id) }"
          @click="toSource(src.id)"
          :aria-label="src.name"
          :title="src.name"
        >
          <fb-icon :name="sourceIcon(src.id)" size="18px" />
          <span class="fb-nav-item-label">{{ src.name }}</span>
        </button>
      </li>
      <li>
        <button
          class="fb-nav-item"
          :class="{ 'is-active': $route.path === '/recent' }"
          @click="toRecent"
          :aria-label="$t('sidebar.recent')"
          :title="$t('sidebar.recent')"
        >
          <fb-icon name="clock" size="18px" />
          <span>{{ $t("sidebar.recent", "Recent") }}</span>
        </button>
      </li>
      <li>
        <button
          class="fb-nav-item"
          :class="{ 'is-active': $route.path === '/starred' }"
          @click="toStarred"
          :aria-label="$t('sidebar.starred')"
          :title="$t('sidebar.starred')"
        >
          <fb-icon name="star" size="18px" />
          <span>{{ $t("sidebar.starred", "Starred") }}</span>
        </button>
      </li>
      <li>
        <button
          class="fb-nav-item"
          :class="{ 'is-active': $route.path === '/shared' }"
          @click="toShared"
          :aria-label="$t('sidebar.sharedWithMe')"
          :title="$t('sidebar.sharedWithMe')"
        >
          <fb-icon name="share" size="18px" />
          <span>{{ $t("sidebar.sharedWithMe", "Shared with me") }}</span>
        </button>
      </li>
      <li>
        <button
          class="fb-nav-item"
          :class="{ 'is-active': $route.path === '/settings/shares' }"
          @click="toShares"
          :aria-label="$t('sidebar.shares', 'Shares')"
          :title="$t('sidebar.shares', 'Shares')"
        >
          <fb-icon name="users" size="18px" />
          <span>{{ $t("sidebar.shares", "Shares") }}</span>
        </button>
      </li>
      <li v-if="trashEnabled">
        <button
          class="fb-nav-item"
          :class="{ 'is-active': $route.path === '/trash' }"
          @click="toTrash"
          :aria-label="$t('sidebar.trash')"
          :title="$t('sidebar.trash')"
        >
          <fb-icon name="trash" size="18px" />
          <span>{{ $t("sidebar.trash", "Trash") }}</span>
        </button>
      </li>
    </ul>

    <!-- Unauthenticated state -->
    <ul class="fb-sidebar-nav" v-else role="list">
      <li v-if="!hideLoginButton">
        <router-link class="fb-nav-item" to="/login">
          <fb-icon name="logout" size="18px" />
          <span>{{ $t("sidebar.login") }}</span>
        </router-link>
      </li>
      <li v-if="signup">
        <router-link class="fb-nav-item" to="/login">
          <fb-icon name="person" size="18px" />
          <span>{{ $t("sidebar.signup") }}</span>
        </router-link>
      </li>
    </ul>

    <!-- Storage meter -->
    <div v-if="isLoggedIn && !disableUsedPercentage" class="fb-sidebar-storage">
      <div class="fb-sidebar-storage-header">
        <span class="fb-sidebar-storage-label">{{
          $t("sidebar.storage")
        }}</span>
        <span
          class="fb-sidebar-storage-badge"
          :class="headerBadgeClass"
        >
          <template v-if="usage.hasQuota">
            {{ usage.usedPercentage }}%
          </template>
          <template v-else-if="usage.hasServerDisk">
            {{ usage.serverPercentage }}%
          </template>
          <template v-else>
            {{ $t("sidebar.unlimited", "Unlimited") }}
          </template>
        </span>
      </div>

      <!-- Active scope / source usage -->
      <div class="fb-sidebar-storage-block">
        <div class="fb-sidebar-source-row">
          <span class="fb-sidebar-row-label">
            <fb-icon name="folder" size="14px" />
            <span class="fb-sidebar-row-name">{{
              activeSourceName || $t("sidebar.myFiles")
            }}</span>
          </span>
          <span class="fb-sidebar-row-value">
            <template v-if="usage.hasQuota">
              <strong>{{ sourceSizeFormatted }}</strong>
              <span class="fb-sidebar-row-sep"> / {{ usage.total }}</span>
            </template>
            <template v-else>
              <strong>{{ sourceSizeFormatted }}</strong>
            </template>
          </span>
        </div>
        <div v-if="usage.hasQuota" class="fb-sidebar-storage-bar">
          <progress-bar
            :val="usage.usedPercentage"
            :size="5"
            :bg-color="'var(--hover)'"
            :bar-color="barColorFor(usage.usedPercentage)"
            :bar-border-radius="4"
          />
        </div>
        <div v-if="usage.hasQuota" class="fb-sidebar-storage-sub">
          <span>{{ $t("sidebar.free", { size: usage.free }) }}</span>
          <span>{{ $t("sidebar.quota", "Quota") }}</span>
        </div>
        <div
          v-if="usage.hasQuota && usage.usedPercentage >= 80"
          class="fb-sidebar-storage-alert"
          :class="usage.usedPercentage >= 95 ? 'is-danger' : 'is-warn'"
        >
          <fb-icon name="info" size="13px" />
          <span>{{
            usage.usedPercentage >= 95
              ? $t("sidebar.nearFullDanger", { free: usage.free })
              : $t("sidebar.nearFullWarn", { free: usage.free })
          }}</span>
        </div>
      </div>

      <!-- Whole server disk (admins only) -->
      <div
        v-if="usage.hasServerDisk"
        class="fb-sidebar-storage-block fb-sidebar-storage-divider"
      >
        <div class="fb-sidebar-disk-row">
          <span class="fb-sidebar-row-label">
            <fb-icon name="hard-drive" size="14px" />
            <span class="fb-sidebar-row-name">{{
              $t("sidebar.serverDisk", "Server disk")
            }}</span>
          </span>
          <span class="fb-sidebar-row-value">
            <strong>{{ usage.serverUsed }}</strong>
            <span class="fb-sidebar-row-sep"> / {{ usage.serverTotal }}</span>
          </span>
        </div>
        <div class="fb-sidebar-storage-bar">
          <progress-bar
            :val="usage.serverPercentage"
            :size="4"
            :bg-color="'var(--hover)'"
            :bar-color="barColorFor(usage.serverPercentage)"
            :bar-border-radius="4"
          />
        </div>
        <div class="fb-sidebar-storage-sub">
          <span>{{ $t("sidebar.free", { size: usage.serverFree }) }}</span>
          <span>{{
            $t("sidebar.usedPct", { pct: usage.serverPercentage })
          }}</span>
        </div>
      </div>
    </div>

    <!-- User footer -->
    <div v-if="isLoggedIn" class="fb-sidebar-footer">
      <button
        class="fb-sidebar-user"
        @click="toProfile"
        :aria-label="$t('settings.profileSettings')"
        :title="$t('settings.profileSettings')"
      >
        <AvatarBadge :user="user" :size="30" />
        <div class="fb-sidebar-user-info">
          <span class="fb-sidebar-username">{{
            user.displayName || user.username
          }}</span>
          <span v-if="user.perm.admin" class="fb-sidebar-role">{{
            $t("settings.admin")
          }}</span>
        </div>
      </button>
      <div class="fb-sidebar-footer-actions">
        <button
          class="fb-icon-btn"
          @click="toggleTheme"
          :aria-label="$t('settings.toggleTheme')"
          :title="$t('settings.toggleTheme')"
        >
          <fb-icon :name="isDark ? 'sun' : 'moon'" size="16px" />
        </button>
        <button
          class="fb-icon-btn"
          @click="openSettingsModal"
          :aria-label="$t('sidebar.settings')"
          :title="$t('sidebar.settings')"
        >
          <fb-icon name="settings" size="16px" />
        </button>
        <button
          v-if="canLogout"
          class="fb-icon-btn"
          @click="logout"
          :aria-label="$t('sidebar.logout')"
          :title="$t('sidebar.logout')"
        >
          <fb-icon name="logout" size="16px" />
        </button>
      </div>
    </div>
  </nav>
</template>

<script>
import { reactive, ref } from "vue";
import { mapActions, mapState } from "pinia";
import { useAuthStore } from "@/stores/auth";
import { useFileStore } from "@/stores/file";
import { useLayoutStore } from "@/stores/layout";
import { useSourceStore } from "@/stores/source";

import * as auth from "@/utils/auth";
import {
  version,
  signup,
  hideLoginButton,
  disableExternal,
  disableUsedPercentage,
  noAuth,
  logoutPage,
  loginPage,
  logoURL,
  trashEnabled,
} from "@/utils/constants";
import { files as api, users } from "@/api";
import {
  toggleTheme as toggleThemeUtil,
  getTheme,
  getMediaPreference,
} from "@/utils/theme";
import ProgressBar from "@/components/ProgressBar.vue";
import FbIcon from "@/components/FbIcon.vue";
import AvatarBadge from "@/components/AvatarBadge.vue";
import prettyBytes from "pretty-bytes";

const USAGE_DEFAULT = {
  used: "0 B",
  total: "0 B",
  free: "0 B",
  usedPercentage: 0,
  hasQuota: false,
  serverUsed: "0 B",
  serverTotal: "0 B",
  serverFree: "0 B",
  serverPercentage: 0,
  hasServerDisk: false,
};

export default {
  name: "sidebar",
  setup() {
    const usage = reactive({ ...USAGE_DEFAULT });
    const sourceDirSize = ref(null);
    const loadingSourceDirSize = ref(false);
    return {
      usage,
      sourceDirSize,
      loadingSourceDirSize,
      usageAbortController: new AbortController(),
      usageFetchSeq: 0,
    };
  },
  components: {
    ProgressBar,
    FbIcon,
    AvatarBadge,
  },
  inject: ["$showError"],
  computed: {
    ...mapState(useAuthStore, ["user", "isLoggedIn"]),
    ...mapState(useFileStore, ["isFiles", "reload"]),
    ...mapState(useLayoutStore, ["currentPromptName", "sidebarCollapsed"]),
    ...mapState(useSourceStore, [
      "sources",
      "hasMultiple",
      "activeId",
      "active",
      "usageVersion",
    ]),
    sourceList() {
      // Once sources are loaded they replace the navigation; while loading on
      // first paint, show the implicit "My Files" so the sidebar is never empty.
      return this.sources.length
        ? this.sources
        : [{ id: 0, name: this.$t("sidebar.myFiles") }];
    },
    isMobileActive() {
      return this.currentPromptName === "sidebar";
    },
    isMyFiles() {
      return this.$route.path.startsWith("/files");
    },
    activeRouteSourceId() {
      return this.$route.params?.sourceId;
    },
    activeSourceName() {
      return this.active?.name ?? "";
    },
    signup: () => signup,
    hideLoginButton: () => hideLoginButton,
    trashEnabled: () => trashEnabled,
    version: () => version,
    disableExternal: () => disableExternal,
    disableUsedPercentage: () => disableUsedPercentage,
    logoURL: () => logoURL,
    canLogout: () => !noAuth && (loginPage || logoutPage !== "/login"),
    isDark() {
      const t = this.user?.theme;
      if (t === "dark") return true;
      if (t === "light") return false;
      return getMediaPreference() === "dark";
    },
    isAdmin() {
      return this.user?.perm?.admin ?? false;
    },
    sourceSizeFormatted() {
      if (this.loadingSourceDirSize) return "…";
      if (this.sourceDirSize === null) return "—";
      return prettyBytes(this.sourceDirSize, { binary: true });
    },
    headerBadgeClass() {
      const pct = this.usage.hasQuota
        ? this.usage.usedPercentage
        : this.usage.hasServerDisk
          ? this.usage.serverPercentage
          : -1;
      if (pct >= 95) return "is-danger";
      if (pct >= 80) return "is-warn";
      if (pct >= 0) return "is-active";
      return "";
    },
  },
  methods: {
    ...mapActions(useLayoutStore, [
      "closeHovers",
      "showHover",
      "openSettings",
      "toggleSidebarCollapsed",
    ]),
    isActiveSource(id) {
      return (
        this.$route.path.startsWith("/files") &&
        String(this.activeRouteSourceId) === String(id)
      );
    },
    sourceIcon(id) {
      return Number(id) === 0 ? "folder" : "folder";
    },
    toSource(id) {
      this.$router.push({ path: `/files/${id}/` });
      this.closeHovers();
    },
    openAddSource() {
      this.showHover("addSource");
    },
    barColorFor(pct) {
      if (pct >= 95) return "#e05252";
      if (pct >= 80) return "#e59500";
      return "var(--accent)";
    },
    abortOngoingFetchUsage() {
      this.usageAbortController.abort();
    },
    async fetchUsage() {
      // Report usage scoped to the active source's root (from Scope onward),
      // along with configured quota (and server disk capacity for admins).
      const path = `/files/${this.activeId}/`;
      if (!this.isLoggedIn || this.disableUsedPercentage) {
        this.sourceDirSize = null;
        this.loadingSourceDirSize = false;
        return Object.assign(this.usage, USAGE_DEFAULT);
      }

      this.abortOngoingFetchUsage();
      this.usageAbortController = new AbortController();
      const seq = ++this.usageFetchSeq;
      this.loadingSourceDirSize = true;

      try {
        const usage = await api.usage(path, this.usageAbortController.signal);
        if (seq !== this.usageFetchSeq) {
          return this.usage;
        }
        const usedBytes = typeof usage.used === "number" ? usage.used : 0;
        const quotaBytes = typeof usage.quota === "number" ? usage.quota : 0;
        const hasQuota = Boolean(usage.hasQuota && quotaBytes > 0);
        const serverTotalBytes =
          typeof usage.serverTotal === "number" ? usage.serverTotal : 0;
        const serverUsedBytes =
          typeof usage.serverUsed === "number" ? usage.serverUsed : 0;
        const hasServerDisk = Boolean(
          usage.hasServerDisk && serverTotalBytes > 0
        );

        this.sourceDirSize = usedBytes;
        Object.assign(this.usage, {
          used: prettyBytes(usedBytes, { binary: true }),
          total: hasQuota ? prettyBytes(quotaBytes, { binary: true }) : "0 B",
          free: hasQuota
            ? prettyBytes(Math.max(0, quotaBytes - usedBytes), { binary: true })
            : "0 B",
          usedPercentage: hasQuota
            ? Math.min(100, Math.round((usedBytes / quotaBytes) * 100))
            : 0,
          hasQuota,
          serverUsed: hasServerDisk
            ? prettyBytes(serverUsedBytes, { binary: true })
            : "0 B",
          serverTotal: hasServerDisk
            ? prettyBytes(serverTotalBytes, { binary: true })
            : "0 B",
          serverFree: hasServerDisk
            ? prettyBytes(Math.max(0, serverTotalBytes - serverUsedBytes), {
                binary: true,
              })
            : "0 B",
          serverPercentage: hasServerDisk
            ? Math.min(
                100,
                Math.round((serverUsedBytes / serverTotalBytes) * 100)
              )
            : 0,
          hasServerDisk,
        });
      } catch (err) {
        if (
          seq !== this.usageFetchSeq ||
          err?.name === "AbortError" ||
          err?.isCanceled ||
          err?.status === 0
        ) {
          return;
        }
        this.sourceDirSize = null;
        Object.assign(this.usage, USAGE_DEFAULT);
      } finally {
        if (seq === this.usageFetchSeq) {
          this.loadingSourceDirSize = false;
        }
      }
      return this.usage;
    },
    toRoot() {
      const sourceStore = useSourceStore();
      this.$router.push({ path: `${sourceStore.filesBase}/` });
      this.closeHovers();
    },
    openSettingsModal() {
      this.openSettings();
      this.closeHovers();
    },
    toRecent() {
      this.$router.push({ path: "/recent" });
      this.closeHovers();
    },
    toStarred() {
      this.$router.push({ path: "/starred" });
      this.closeHovers();
    },
    toShared() {
      this.$router.push({ path: "/shared" });
      this.closeHovers();
    },
    toTrash() {
      this.$router.push({ path: "/trash" });
      this.closeHovers();
    },
    toShares() {
      this.$router.push({ path: "/settings/shares" });
      this.closeHovers();
    },
    toProfile() {
      this.$router.push({ path: "/settings/profile" });
      this.closeHovers();
    },
    logout: auth.logout,
    async toggleTheme() {
      toggleThemeUtil();
      const newTheme = getTheme();
      if (this.user) {
        const data = { id: this.user.id, theme: newTheme };
        await users.update(data, ["theme"]).catch(() => {});
        const authStore = useAuthStore();
        authStore.updateUser(data);
      }
    },
  },
  watch: {
    $route: {
      handler() {
        this.closeHovers();
      },
      immediate: true,
    },
    active: {
      handler() {
        this.fetchUsage();
      },
      immediate: true,
    },
    isLoggedIn(val) {
      if (val) {
        this.fetchUsage();
      }
    },
    reload(val) {
      if (val) {
        this.fetchUsage();
      }
    },
    usageVersion() {
      this.fetchUsage();
    },
  },
  unmounted() {
    this.abortOngoingFetchUsage();
  },
};
</script>

<style scoped>
/* Backdrop (mobile only — hidden on desktop via CSS) */
.fb-sidebar-backdrop {
  display: none;
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.35);
  z-index: 99998;
  animation: fbfade 0.15s ease;
}

@media (max-width: 736px) {
  .fb-sidebar-backdrop {
    display: block;
  }
}

/* Sidebar shell */
.fb-sidebar {
  display: flex;
  flex-direction: column;
  width: 256px;
  flex-shrink: 0;
  height: 100%;
  overflow-y: auto;
  background: var(--sidebar);
  border-right: 1px solid var(--border);
  padding: 0 0 12px;
  transition: width 0.16s ease;
}

/* Logo header */
.fb-sidebar-header {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 12px 12px 8px;
  flex-shrink: 0;
}

.fb-sidebar-brand {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: 1;
  min-width: 0;
  padding: 6px 8px;
  border: none;
  background: transparent;
  border-radius: 8px;
  cursor: pointer;
  text-align: left;
  transition: background 0.1s;
}

.fb-sidebar-brand:hover {
  background: var(--hover);
}

.fb-sidebar-collapse-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--faint);
  cursor: pointer;
  flex-shrink: 0;
  transition:
    background 0.1s,
    color 0.1s;
}

.fb-sidebar-collapse-btn:hover {
  background: var(--hover);
  color: var(--text);
}

.fb-sidebar-logo-chip {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  overflow: hidden;
}

.fb-sidebar-logo-chip img {
  width: 100%;
  height: 100%;
  object-fit: contain;
}

.fb-sidebar-wordmark {
  font-size: 16px;
  font-weight: 650;
  letter-spacing: -0.3px;
  color: var(--text);
  white-space: nowrap;
}

/* Nav list */
.fb-sidebar-nav {
  list-style: none;
  margin: 4px 0 0;
  padding: 0 8px;
  flex-shrink: 0;
}

.fb-sidebar-nav li {
  margin: 1px 0;
}

/* Nav item — shared base for button, router-link, and placeholder */
.fb-nav-item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 8px 10px;
  border-radius: 8px;
  font-size: 13.5px;
  font-weight: 500;
  color: var(--dim);
  background: transparent;
  border: none;
  cursor: pointer;
  text-align: left;
  text-decoration: none;
  transition:
    background 0.1s,
    color 0.1s;
  line-height: 1.3;
}

.fb-nav-item:hover {
  background: var(--hover);
  color: var(--text);
}

.fb-nav-item.is-active,
.router-link-active.fb-nav-item {
  background: var(--sel);
  color: var(--accent);
}

.fb-nav-item-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Placeholder items (Coming soon) */
.fb-nav-item--placeholder {
  opacity: 0.38;
  cursor: not-allowed;
  pointer-events: none;
}

/* Storage meter */
.fb-sidebar-storage {
  margin: auto 12px 0;
  padding: 12px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 10px;
  flex-shrink: 0;
}

.fb-sidebar-storage-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 8px;
}

.fb-sidebar-storage-label {
  font-size: 11.5px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--dim);
}

.fb-sidebar-storage-badge {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 7px;
  border-radius: 999px;
  background: var(--hover);
  color: var(--dim);
  font-variant-numeric: tabular-nums;
}

.fb-sidebar-storage-badge.is-active {
  color: var(--accent);
}

.fb-sidebar-storage-badge.is-warn {
  background: rgba(229, 149, 0, 0.14);
  color: #e59500;
}

.fb-sidebar-storage-badge.is-danger {
  background: rgba(224, 82, 82, 0.14);
  color: #e05252;
}

.fb-sidebar-storage-block {
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.fb-sidebar-storage-divider {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
}

.fb-sidebar-source-row,
.fb-sidebar-disk-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
}

.fb-sidebar-row-label {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--text);
  font-weight: 500;
  min-width: 0;
}

.fb-sidebar-row-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.fb-sidebar-row-value {
  color: var(--text);
  font-size: 12px;
  flex-shrink: 0;
  font-variant-numeric: tabular-nums;
}

.fb-sidebar-row-value strong {
  font-weight: 600;
}

.fb-sidebar-row-sep {
  color: var(--dim);
  font-weight: 400;
}

.fb-sidebar-storage-bar {
  margin-top: 2px;
}

.fb-sidebar-storage-sub {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 11px;
  color: var(--dim);
  font-variant-numeric: tabular-nums;
}

.fb-sidebar-storage-alert {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin-top: 6px;
  padding: 6px 8px;
  border-radius: 7px;
  font-size: 11px;
  line-height: 1.35;
  font-weight: 500;
}

.fb-sidebar-storage-alert :deep(svg) {
  flex-shrink: 0;
  margin-top: 1px;
}

.fb-sidebar-storage-alert.is-warn {
  background: color-mix(in srgb, #e59500 14%, transparent);
  color: #c27800;
  border: 1px solid color-mix(in srgb, #e59500 32%, transparent);
}

.fb-sidebar-storage-alert.is-danger {
  background: color-mix(in srgb, #e05252 14%, transparent);
  color: #cf3636;
  border: 1px solid color-mix(in srgb, #e05252 35%, transparent);
}

/* User footer */
.fb-sidebar-footer {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px 4px;
  margin-top: 10px;
  border-top: 1px solid var(--border);
  flex-shrink: 0;
}

.fb-sidebar-user {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
  min-width: 0;
  border: none;
  background: transparent;
  cursor: pointer;
  padding: 4px 6px;
  border-radius: 8px;
  text-align: left;
  transition: background 0.1s;
}

.fb-sidebar-user:hover {
  background: var(--hover);
}

.fb-sidebar-user-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.fb-sidebar-username {
  font-size: 13px;
  font-weight: 500;
  color: var(--text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.fb-sidebar-role {
  font-size: 11px;
  color: var(--dim);
}

.fb-sidebar-footer-actions {
  display: flex;
  gap: 2px;
  flex-shrink: 0;
}

.fb-icon-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--faint);
  cursor: pointer;
  transition:
    background 0.1s,
    color 0.1s;
  padding: 0;
}

.fb-icon-btn:hover {
  background: var(--hover);
  color: var(--text);
}

/* Source section header */
.fb-nav-section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 10px 2px;
  margin-top: 4px;
}

.fb-nav-section-label {
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.05em;
  text-transform: uppercase;
  color: var(--dim);
}

.fb-nav-section-add {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 4px;
  border: none;
  background: transparent;
  color: var(--faint);
  cursor: pointer;
  transition:
    background 0.1s,
    color 0.1s;
  padding: 0;
}

.fb-nav-section-add:hover {
  background: var(--hover);
  color: var(--accent);
}

/* Collapse toggle is a desktop-only affordance */
@media (max-width: 736px) {
  .fb-sidebar-collapse-btn {
    display: none;
  }
}

/* --- Collapsed rail (desktop only) --- */
@media (min-width: 737px) {
  .fb-sidebar.collapsed {
    width: 68px;
  }

  /* Header stacks the logo above the toggle, both centered */
  .fb-sidebar.collapsed .fb-sidebar-header {
    flex-direction: column;
    gap: 6px;
    padding: 12px 0 8px;
  }

  .fb-sidebar.collapsed .fb-sidebar-brand {
    flex: 0 0 auto;
    justify-content: center;
    padding: 6px;
  }

  .fb-sidebar.collapsed .fb-sidebar-wordmark {
    display: none;
  }

  /* Nav items become icon-only, centered (tooltips via title attr) */
  .fb-sidebar.collapsed .fb-sidebar-nav {
    padding: 0 10px;
  }

  .fb-sidebar.collapsed .fb-nav-item {
    justify-content: center;
    padding: 8px 0;
  }

  /* Hide only the text label, never the FbIcon (its root is span.fb-icon) */
  .fb-sidebar.collapsed .fb-nav-item span:not(.fb-icon) {
    display: none;
  }

  /* Hide the storage meter in the rail */
  .fb-sidebar.collapsed .fb-sidebar-storage {
    display: none;
  }

  /* Footer collapses to avatar + stacked action icons */
  .fb-sidebar.collapsed .fb-sidebar-footer {
    flex-direction: column;
    gap: 6px;
    padding: 10px 0 4px;
    margin-top: auto;
  }

  .fb-sidebar.collapsed .fb-sidebar-user {
    justify-content: center;
    padding: 4px;
  }

  .fb-sidebar.collapsed .fb-sidebar-user-info {
    display: none;
  }

  /* Collapsed rail: keep only the avatar, hide settings/logout actions */
  .fb-sidebar.collapsed .fb-sidebar-footer-actions {
    display: none;
  }
}
</style>
