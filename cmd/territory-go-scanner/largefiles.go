package main

import (
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"log"
	"sort"
)

// Declarations longer than this are data, and left out of large files.
const maxLargeFileDecl = 100000

// A file over -maxfullsize is mostly generated code: an API client, or tables
// of data. All of it is type checked, so that the code using it is linked, but
// of its declarations only those used are output: by the other files, or by a
// declaration that is.
type largeFile struct {
	file *ast.File
	src  []byte
	info *types.Info       // nil if the file's package is not output
	used map[ast.Decl]bool // true once what the declaration uses is marked too
}

type largeFiles map[string]*largeFile

// markUses marks the declarations in large files that the code under n refers
// to, and those that they refer to in turn.
func (l largeFiles) markUses(fset *token.FileSet, n ast.Node, info *types.Info) {
	if len(l) == 0 {
		return
	}
	ast.Inspect(n, func(n ast.Node) bool {
		ident, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		obj := info.Uses[ident]
		if obj == nil {
			return true
		}
		if _, ok := obj.(*types.PkgName); ok {
			return true
		}
		file := fset.File(obj.Pos())
		if file == nil {
			return true
		}
		if lf, ok := l[file.Name()]; ok {
			lf.mark(obj.Pos())
		}
		return true
	})
}

func (lf *largeFile) mark(pos token.Pos) {
	decls := lf.file.Decls
	i := sort.Search(len(decls), func(i int) bool { return decls[i].End() > pos })
	if i < len(decls) && decls[i].Pos() <= pos {
		if _, seen := lf.used[decls[i]]; !seen {
			lf.used[decls[i]] = false
		}
	}
}

func (l largeFiles) process(repoDir string, fset *token.FileSet, nodesWriter, indexWriter io.Writer) error {
	for more := true; more; {
		more = false
		for _, lf := range l {
			if lf.info == nil {
				continue
			}
			for decl, done := range lf.used {
				if !done {
					lf.used[decl] = true
					l.markUses(fset, decl, lf.info)
					more = true
				}
			}
		}
	}

	for name, lf := range l {
		if lf.info == nil {
			continue
		}
		var decls []ast.Decl
		for _, decl := range lf.file.Decls {
			if _, ok := lf.used[decl]; ok && decl.End()-decl.Pos() <= maxLargeFileDecl {
				decls = append(decls, decl)
			}
		}
		log.Printf("Large file (%d bytes), %d of %d declarations used: %s", len(lf.src), len(decls), len(lf.file.Decls), name)
		if len(decls) == 0 {
			continue
		}
		if err := processAndStreamFile(repoDir, fset, lf.file, decls, lf.info, lf.src, nodesWriter, indexWriter); err != nil {
			log.Printf("Error processing file %s: %v", name, err)
		}
	}
	return nil
}
