# internal/semantic

A photograph found by what is in it (#505), opt-in, with Google's SigLIP 2
base: on 500 COCO photographs and thirty queries it scored 0.81 in Spanish
and 0.86 in English, against M-CLIP's 0.57 in Spanish. The helper that runs
the model is `internal/embed`.

- **Vectors are a table of their own, searched by brute force in Go.**
  pgvector is one engine of three behind a superuser, MySQL's `VECTOR` has no
  distance outside HeatWave, SQLite's extension is C. 50,000 photographs are
  34 ms over int8, exact. The index is built on the first search and dropped
  ten minutes after the last.
- **A delete or a move makes the next search read the table again** (#679,
  `files.WithGone`).
- The one ranked bucket of the search page, so it has no cursor.
  `semantic.Floor` is 0.06.
- **A vector is read off the thumbnails' decode** (#519):
  `semantic.Service` is a `thumb.Reader`, handed the picture fitted in 300
  pixels when `WantsEmbedding` says so. What no thumbnail pass will decode
  again goes through `thumb.Look`. A refusal comes back in a week. The model
  name carries `semantic.Pipeline`, so vectors made differently never share
  an index.
- **"More like this" is the photograph's own vector as the query** (#514),
  ten results, `semantic.SimilarFloor` 0.77: unrelated photographs reach 0.79
  only at the 99th percentile, three of horses sit at 0.79 to 0.80.
- **The tokenizer and the resize are Go, and bit-exact**: Gemma's from a
  compact `tokenizer.bin`, checked id for id; PIL's bilinear to the last
  fixed-point bit, because an int8 tower turns a level of difference into a
  vector at 0.995.
