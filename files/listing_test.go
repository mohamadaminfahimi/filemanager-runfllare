package files

import (
	"reflect"
	"testing"
)

func TestNameSortMatchesDirectionAndKeepsDirectoriesFirst(t *testing.T) {
	for _, tc := range []struct {
		name string
		asc  bool
		want []string
	}{
		{"ascending", true, []string{"folder", "a.mp4", "B.mp4", "video2.mp4", "video10.mp4"}},
		{"descending", false, []string{"folder", "video10.mp4", "video2.mp4", "B.mp4", "a.mp4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := Listing{
				Sorting: Sorting{By: "name", Asc: tc.asc},
				Items: []*FileInfo{
					{Name: "video10.mp4"}, {Name: "a.mp4"},
					{Name: "folder", IsDir: true}, {Name: "B.mp4"}, {Name: "video2.mp4"},
				},
			}
			listing.ApplySort()
			var got []string
			for _, item := range listing.Items {
				got = append(got, item.Name)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("names = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSliceListingPaginationAndBounds(t *testing.T) {
	items := []*FileInfo{
		{Name: "d1", IsDir: true},
		{Name: "a.txt"},
		{Name: "b.txt"},
		{Name: "c.txt"},
		{Name: "d.txt"},
	}

	page1 := &FileInfo{Listing: &Listing{Items: append([]*FileInfo(nil), items...), NumDirs: 1, NumFiles: 4}}
	page1.SliceListing(0, 2)
	if page1.TotalCount != 5 || !page1.HasMore || page1.Offset != 0 || len(page1.Items) != 2 {
		t.Fatalf("unexpected page1 state: total=%d hasMore=%v offset=%d len=%d", page1.TotalCount, page1.HasMore, page1.Offset, len(page1.Items))
	}
	if page1.Items[0].Name != "d1" || page1.Items[1].Name != "a.txt" {
		t.Fatalf("unexpected page1 items: %+v", page1.Items)
	}

	page2 := &FileInfo{Listing: &Listing{Items: append([]*FileInfo(nil), items...), NumDirs: 1, NumFiles: 4}}
	page2.SliceListing(2, 3)
	if page2.TotalCount != 5 || page2.HasMore || page2.Offset != 2 || len(page2.Items) != 3 {
		t.Fatalf("unexpected page2 state: total=%d hasMore=%v offset=%d len=%d", page2.TotalCount, page2.HasMore, page2.Offset, len(page2.Items))
	}

	pastEnd := &FileInfo{Listing: &Listing{Items: append([]*FileInfo(nil), items...), NumDirs: 1, NumFiles: 4}}
	pastEnd.SliceListing(10, 5)
	if pastEnd.TotalCount != 5 || pastEnd.HasMore || pastEnd.Offset != 5 || len(pastEnd.Items) != 0 {
		t.Fatalf("unexpected pastEnd state: total=%d hasMore=%v offset=%d len=%d", pastEnd.TotalCount, pastEnd.HasMore, pastEnd.Offset, len(pastEnd.Items))
	}
}
