// Package ai holds what an answer for an outside agent is built with: the form
// free text from the chain takes, a byte budget for the answer, a check that no
// other string gets into an answer type, and the Facade that builds the
// answers from storage read ports.
//
// # Text from the chain
//
// Token names, log strings and verified sources are written by whoever sends a
// transaction. They enter an answer only as Untrusted, which is written as
//
//	{"untrusted_onchain_data":true,"value":"...","truncated":false}
//
// This separates data from instructions by structure. It does not prevent
// prompt injection: the words of the text reach the agent, and whether the
// agent follows them is outside this package.
//
// The value keeps the graphic characters of Unicode (letters, marks, numbers,
// punctuation, symbols and spaces) and is cleaned in this order:
//
//   - A run of bytes that is not UTF-8 becomes one U+FFFD.
//   - Tab, the line breaks (LF, VT, FF, CR, NEL), the line and paragraph
//     separators and every space (Zs) each become one ordinary space, so
//     words stay apart. The line structure of a source is lost.
//   - Every other character that is not graphic is removed: controls (Cc),
//     format characters (Cf), private use (Co) and unassigned code points
//     (Cn, noncharacters included).
//   - Removed too: variation selectors, the Other_Default_Ignorable_Code_Point
//     property (the combining grapheme joiner, the Hangul fillers) and a
//     listed few blank letters, symbols and marks (U+2800 and others).
//
// This is not a promise that every character left can be seen. Which code
// points are assigned follows the Unicode version of the Go toolchain that
// built the binary, and how a font draws them is outside this package.
//
// The cleaning loses text:
//
//   - Removing U+200C and U+200D changes the spelling of some languages
//     (Persian, several Indic scripts).
//   - The Arabic number and verse signs of category Cf, which are visible, are
//     removed, as are the like signs of other scripts.
//   - Joined emoji and subdivision flags fall apart into their parts.
//
// A long run of combining marks is kept.
//
// MaxTextBytes counts the UTF-8 bytes of the cleaned value, not of its JSON
// form. A longer text is cut between code points (a letter may lose a mark
// that followed it) and "truncated" says so. Removing characters is not
// truncation and is not reported.
//
// # Budget
//
// Marshal writes a list of items within a budget of encoded bytes and drops
// whole items, the lowest priority first. The budget covers that list, not
// what a transport writes around it.
//
// # Facade
//
// Facade answers two questions: a Dossier of an address or a transaction, and
// the FundFlow around an account. It reads through the ports of pkg/core/port
// that it is given, in the store's read snapshot when it has one, and states
// the height it read at. What the store does not have is reported as not
// available (SectionState), never as zero or as an empty list. It reads a
// bounded number of records, so a number taken over part of a history names
// that part (Window, SectionState, EdgeWindow).
//
// A store that is a port.RelationalReader (PostgreSQL) is asked through
// pkg/query for the edges of a flow and the token list of a dossier: the
// newest transfers, inside the block range. Another store is read through
// ports that list some histories oldest first only, so a range does not reach
// past what was read. The answers say which was done.
//
// A request reads for at most Options.Timeout and then fails with
// ErrDeadline. Names and symbols in an answer are cut shorter than
// MaxTextBytes.
//
// The package reaches no node, no storage implementation and no chain profile
// (TestPackageReachesNoNodeStorageOrChain).
package ai
