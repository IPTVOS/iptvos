package manage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// prefill makes a new storefront ready to look at: its pages written with its
// name (storefront.Writer, fill.go), terms and privacy pages linked from the
// checkout, demo posts and reviews, a logo and a browser icon made from the
// name and colour, the site's title and description, and the support address
// and hours. A storefront started from a template keeps the build of the
// template's pages and gets texts of its own in them. Nothing is marked as
// sample text but the demo posts and reviews; the owner edits what they like.
// A copy bank that cannot be read is an error (errCopyBank): the storefront
// is not made.
func (s *Service) prefill(ctx context.Context, f *store.Storefront, a actor, fromTemplate bool) error {
	w, email, err := s.writerFor(ctx, f, a)
	if err != nil {
		return err
	}
	if fromTemplate {
		err = s.rewriteCopied(ctx, f, w)
	} else {
		err = s.writePages(ctx, f, w, false)
	}
	if err == nil {
		err = s.addLegal(ctx, f, w)
	}
	if err == nil {
		err = s.addDemoContent(ctx, f, w)
	}
	if err != nil {
		return err
	}
	// colours and a hero of its own, away from the panel's other storefronts
	// of the theme: two new storefronts of one theme do not look alike (a
	// colour the owner picked stays)
	if !fromTemplate {
		others, err := s.sameTheme(ctx, f)
		if err != nil {
			return err
		}
		if clean, err := storefront.CleanTokens(f.ThemeID, w.Look(f.Tokens, others)); err == nil {
			f.Tokens = clean
		}
	}
	if err := s.heroImage(ctx, f); err != nil {
		return err
	}
	return s.identity(ctx, f, w, email)
}

// identity fills what a storefront still lacks of its own and saves it: a
// logo and a browser icon made from the name and colour, the site's title
// and description, the support address and hours, the refund line.
func (s *Service) identity(ctx context.Context, f *store.Storefront, w *storefront.Writer, email string) error {
	tok := storefront.Tokens(f.ThemeID, f.Tokens)
	if f.Logo == "" {
		if path, err := s.addMark(ctx, f, "logo", storefront.LogoSVG(f.Name, tok["primary"], tok["primary_fg"], tok["fg"]), 64); err == nil {
			f.Logo = path
		}
	}
	if f.Favicon == "" {
		if path, err := s.addMark(ctx, f, "favicon", storefront.FaviconSVG(f.Name, tok["primary"], tok["primary_fg"]), 64); err == nil {
			f.Favicon = path
		}
	}
	if len(f.SEO.Title) == 0 && len(f.SEO.Description) == 0 {
		f.SEO = w.SEO()
	}
	if f.Support.Email == "" {
		f.Support.Email = email
	}
	if len(f.Support.Hours) == 0 {
		f.Support.Hours = w.SupportHours()
	}
	if len(f.Legal.Refund) == 0 {
		f.Legal.Refund = w.Refund()
	}
	saved, err := s.st.SaveStorefront(ctx, f)
	if err != nil {
		return err
	}
	*f = *saved
	return nil
}

// sameTheme returns the tokens of the panel's other storefronts (not closed)
// of f's theme.
func (s *Service) sameTheme(ctx context.Context, f *store.Storefront) ([]map[string]string, error) {
	list, err := s.st.ListStorefronts(ctx, store.StorefrontFilter{NotClosed: true, ExcludeIDs: []int64{f.ID}})
	if err != nil {
		return nil, err
	}
	var out []map[string]string
	for _, o := range list {
		if o.ThemeID == f.ThemeID && o.Landing != "spa" {
			out = append(out, o.Tokens)
		}
	}
	return out, nil
}

// addMark stores a generated SVG of the storefront as an asset and returns
// its path.
func (s *Service) addMark(ctx context.Context, f *store.Storefront, kind string, svg []byte, height int) (string, error) {
	sum := sha256.Sum256(svg)
	name := hex.EncodeToString(sum[:])[:32] + ".svg"
	if err := s.writeMedia(f.Slug, name, svg); err != nil {
		return "", err
	}
	path := "/sf/media/" + f.Slug + "/" + name
	if _, err := s.st.AddStorefrontAsset(ctx, store.StorefrontAsset{StorefrontID: f.ID, Path: path, Kind: kind, Width: height, Height: height, Bytes: len(svg)}); err != nil {
		return "", err
	}
	return path, nil
}
