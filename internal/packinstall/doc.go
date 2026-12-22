// Package packinstall puts a node pack into a server's packs directory, takes
// one out and says what is there: the operator half of internal/nodepack.
//
// It runs on the machine that holds packs.dir and nowhere else. A pack is
// somebody else's code and routing, loaded once and served to every tenant, so
// there is no HTTP operation, no upload and no fetch behind it: whoever can
// write packs.dir already decides what the server runs, and this package only
// makes that write a checked one.
//
// Three rules hold whatever fails:
//
//   - The source is read once. Its bytes are checked, written to a staging
//     directory and checked again from there, so a file that changes while an
//     install runs cannot get in after the check.
//   - The live directory changes last, by rename, and only once the server's
//     own loader has accepted the whole set of packs that would be there. A
//     pack that would stop the next boot never arrives.
//   - Everything unfinished has a name the loader passes over
//     (nodepack.WorkPrefix), so an install that was killed leaves a server that
//     still boots, and the next install or uninstall tidies up after it.
package packinstall
