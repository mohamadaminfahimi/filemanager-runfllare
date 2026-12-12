import { defineStore } from "pinia";

export const useFileStore = defineStore("file", {
  // convert to a function
  state: (): {
    req: Resource | null;
    oldReq: Resource | null;
    reload: boolean;
    // Uploads must reveal the new contents instead of restoring the scroll
    // position captured before the listing was reloaded.
    resetScroll: boolean;
    selected: number[];
    selectionAnchor: number | null;
    multiple: boolean;
    isFiles: boolean;
    preselect: string | null;
    loadingMore: boolean;
  } => ({
    req: null,
    oldReq: null,
    reload: false,
    resetScroll: false,
    selected: [],
    selectionAnchor: null,
    multiple: false,
    isFiles: false,
    preselect: null,
    loadingMore: false,
  }),
  getters: {
    selectedCount: (state) => state.selected.length,
    // route: () => {
    //   const routerStore = useRouterStore();
    //   return routerStore.router.currentRoute;
    // },
    // isFiles: (state) => {
    //   const layoutStore = useLayoutStore();
    //   return !layoutStore.loading && state.route._value.name === "Files";
    // },
    isListing: (state) => {
      return state.isFiles && state?.req?.isDir;
    },
  },
  actions: {
    // no context as first argument, use `this` instead
    toggleMultiple() {
      this.multiple = !this.multiple;
    },
    updateRequest(value: Resource | null) {
      this.oldReq = this.req;
      this.req = value;
      this.selected = [];
      this.selectionAnchor = null;
      this.loadingMore = false;
    },
    appendListingItems(newItems: ResourceItem[], hasMore: boolean) {
      if (!this.req || !this.req.isDir) return;
      const baseIndex = this.req.items.length;
      const normalized = newItems.map((item, idx) => ({
        ...item,
        index: baseIndex + idx,
      }));
      this.req.items.push(...normalized);
      this.req.hasMore = hasMore;
    },
    clearSelection() {
      this.selected = [];
      this.selectionAnchor = null;
    },
    removeSelected(value: any) {
      const i = this.selected.indexOf(value);
      if (i === -1) return;
      this.selected.splice(i, 1);
    },
    // easily reset state using `$reset`
    clearFile() {
      this.$reset();
    },
  },
});
