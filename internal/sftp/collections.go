package sftp

import (
	"context"
	"os"
	"path"
	"strings"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/faces"
	"github.com/stratus-private-cloud/stratus-backend/internal/music"
	"github.com/stratus-private-cloud/stratus-backend/internal/timeline"
	"github.com/stratus-private-cloud/stratus-backend/internal/trash"
)

// The generated collections beside /files (#644): the library by date, by tag
// and by person, the playlists and the trash, read-only like their WebDAV
// twins and named by the same feature packages, so a path here and a path
// there are the same path.

// Sources are what the generated collections are read from. A nil field
// leaves its collection out of the root.
type Sources struct {
	// Dates is the library by date, for photos/ and videos/.
	Dates timeline.Source
	// Music is the library by artist and album.
	Music music.Source
	// People are the faces grouped into people, and Faces whether that is on:
	// off, the folder is there and empty, as it is over WebDAV.
	People faces.TreeSource
	Faces  func() bool
	// Trash is what was deleted, which is also where it is put back from and
	// destroyed: a rename into /files and a remove, as WebDAV's MOVE and
	// DELETE are.
	Trash Trash
	// Playlists are generated .m3u8 files whose entries are paths under
	// /files, which over SFTP are paths too.
	Playlists Playlists
}

// Trash is the trash as a tree, and the two things done to a whole deletion.
type Trash interface {
	trash.Source
	RestoreTo(ctx context.Context, owner, batch, to string) (db.File, error)
	DestroyTrashed(ctx context.Context, owner, batch string) (int, int64, error)
}

// Playlists is what the playlists collection reads.
type Playlists interface {
	Playlists(ctx context.Context, owner string) ([]db.Playlist, error)
	Playlist(ctx context.Context, owner string, id int64) (db.Playlist, []db.Track, error)
}

// node is one place in a generated collection: a folder, a row whose bytes
// are a blob, or bytes generated here.
type node struct {
	name string
	dir  bool
	file db.File
	body []byte
	// batch is the deletion a node of the trash is, and empty for anything
	// that is not a whole deletion.
	batch string
}

func (n node) info() info {
	size := n.file.Size
	if n.body != nil {
		size = int64(len(n.body))
	}
	return info{name: n.name, size: size, mtime: n.file.MTime, dir: n.dir}
}

// collection is one generated collection for the length of one request.
type collection interface {
	resolve(ctx context.Context, rel string) (node, error)
	children(ctx context.Context, rel string) ([]node, error)
}

// featureTree is the shape internal/timeline, internal/music, internal/faces and
// internal/trash each already have.
type featureTree[N any] interface {
	Resolve(ctx context.Context, name string) (N, error)
	Children(ctx context.Context, n N) ([]N, error)
}

type treeCollection[N any] struct {
	t    featureTree[N]
	node func(N) node
}

func (c treeCollection[N]) resolve(ctx context.Context, rel string) (node, error) {
	n, err := c.t.Resolve(ctx, rel)
	if err != nil {
		return node{}, err
	}
	return c.node(n), nil
}

func (c treeCollection[N]) children(ctx context.Context, rel string) ([]node, error) {
	n, err := c.t.Resolve(ctx, rel)
	if err != nil {
		return nil, err
	}
	kids, err := c.t.Children(ctx, n)
	if err != nil {
		return nil, err
	}
	out := make([]node, 0, len(kids))
	for _, k := range kids {
		out = append(out, c.node(k))
	}
	return out, nil
}

// opener opens a collection for owner.
type opener func(owner string) collection

// openers are the collections sources has, by the name the root lists them
// under -- the names the WebDAV root uses.
func openers(s Sources) map[string]opener {
	out := map[string]opener{}
	if s.Dates != nil {
		for name, kind := range map[string]db.Kind{"photos": db.KindImage, "videos": db.KindVideo} {
			out[name] = func(owner string) collection {
				return treeCollection[timeline.Node]{t: timeline.New(s.Dates, owner, kind), node: func(n timeline.Node) node {
					return node{name: n.Base(), dir: n.Dir, file: n.Capture.File}
				}}
			}
		}
	}
	if s.Music != nil {
		out["music"] = func(owner string) collection {
			return treeCollection[music.Node]{t: music.NewTree(s.Music, owner), node: func(n music.Node) node {
				return node{name: n.Base(), dir: n.Dir, file: n.Track.File}
			}}
		}
	}
	if s.People != nil {
		out["people"] = func(owner string) collection {
			on := s.Faces != nil && s.Faces()
			return treeCollection[faces.Node]{t: faces.NewTree(s.People, owner, on), node: func(n faces.Node) node {
				return node{name: n.Name, dir: n.Dir, file: n.File}
			}}
		}
	}
	if s.Trash != nil {
		out["trash"] = func(owner string) collection {
			return treeCollection[trash.Node]{t: trash.New(s.Trash, owner), node: func(n trash.Node) node {
				nd := node{name: n.Name, dir: n.Dir, file: n.Row.File}
				if n.Deletion {
					nd.batch = n.Row.Batch
				}
				return nd
			}}
		}
	}
	if s.Playlists != nil {
		out["playlists"] = func(owner string) collection { return &playlists{source: s.Playlists, owner: owner} }
	}
	return out
}

// playlists are the owner's playlists as .m3u8 files, generated per request
// as the WebDAV mount does, with the names internal/music gives them.
type playlists struct {
	source Playlists
	owner  string
}

func (p *playlists) resolve(ctx context.Context, rel string) (node, error) {
	rel = strings.Trim(path.Clean("/"+rel), "/")
	if rel == "" {
		return node{dir: true}, nil
	}
	all, err := p.source.Playlists(ctx, p.owner)
	if err != nil {
		return node{}, err
	}
	named, _ := music.PlaylistNames(all)
	pl, ok := named[rel]
	if !ok {
		return node{}, os.ErrNotExist
	}
	return p.generate(ctx, rel, pl)
}

func (p *playlists) children(ctx context.Context, rel string) ([]node, error) {
	if strings.Trim(rel, "/") != "" {
		return nil, os.ErrNotExist
	}
	all, err := p.source.Playlists(ctx, p.owner)
	if err != nil {
		return nil, err
	}
	named, order := music.PlaylistNames(all)
	out := make([]node, 0, len(order))
	for _, name := range order {
		// Generated to be listed, because a listing carries each file's size
		// and a client reads up to it; a person has tens of playlists, not
		// thousands.
		n, err := p.generate(ctx, name, named[name])
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func (p *playlists) generate(ctx context.Context, name string, pl db.Playlist) (node, error) {
	pl, tracks, err := p.source.Playlist(ctx, p.owner, pl.ID)
	if err != nil {
		return node{}, mapErr(err)
	}
	return node{name: name, file: db.File{MTime: pl.Changed}, body: music.M3U8(pl, tracks, "/"+tree+"/")}, nil
}
