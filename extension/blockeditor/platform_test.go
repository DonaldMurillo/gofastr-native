//gofastr:test-reads render/android/
//gofastr:test-reads render/ios/

package blockeditor_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestAndroidAdapterCompilesAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	jar := androidJar()
	if jar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}
	tmp := t.TempDir()
	bindDir := filepath.Join(tmp, "blockeditorbind")
	mustErr(t, os.MkdirAll(bindDir, 0o755))
	bindStub := filepath.Join(bindDir, "Blockeditorbind.java")
	stubSrc := `package blockeditorbind;

public abstract class Blockeditorbind {
    public static native String save(String session, String revision, String title, String markdown);
    public static native String leave(String session, String revision, String title, String markdown);
    public static native void cancel(String session);
    public static native byte[] loadPicture(String session, String request, String address) throws Exception;
    public static native String uploadPicture(String session, String request, String name, byte[] data);
    public static native void cancelPicture(String session, String request);
}
`
	mustErr(t, os.WriteFile(bindStub, []byte(stubSrc), 0o600))
	renderer := filepath.Join("..", "..", "render", "android")
	classes := filepath.Join(tmp, "classes")
	mustErr(t, os.MkdirAll(classes, 0o755))
	args := []string{"--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-Xlint:-options", "-Werror",
		"-classpath", jar, "-d", classes,
		bindStub,
		filepath.Join(renderer, "ExtensionHost.java"),
		filepath.Join(renderer, "Extensions.java"),
		"BlockEditorCore.java",
		"BlockEditorMedia.java",
		"GofastrBlockEditor.java"}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against %s: %v\n%s", filepath.Base(filepath.Dir(jar)), err, output)
	}
}

func TestAndroidCoreOnJVM(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	tmp := t.TempDir()
	testFile := filepath.Join(tmp, "BlockEditorCoreTest.java")
	source := `package dev.gofastr.blockeditor;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Deque;
import java.util.List;

public final class BlockEditorCoreTest {
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    public static void main(String[] args) {
        testMarkdownRoundTrip();
        testDocumentValidation();
        testEnterSplitPreservation();
        testSaveCoordinator();
        testAutoSave();
        testShownTokens();
        testTextBase();
        testTriggersActionsAndTokens();
        testPicturesAndTables();
        System.out.println("BlockEditorCoreTest OK");
    }

    static String describe(String markdown) {
        final String U = "\037", R = "\036", C = "\035", W = "\034";
        StringBuilder out = new StringBuilder();
        List<BlockEditorCore.Block> blocks = BlockEditorCore.parseMarkdown(markdown, Integer.MAX_VALUE);
        for (BlockEditorCore.Block b : blocks) {
            out.append("B").append(U).append(b.kind).append(U).append(b.text).append(R);
            BlockEditorCore.Picture p = "picture".equals(b.kind) ? BlockEditorCore.parsePicture(b.text) : null;
            if (p != null) {
                out.append("P").append(U).append(p.alt).append(U).append(p.address).append(U).append(p.title).append(U).append(BlockEditorCore.renderPicture(p)).append(R);
            }
            BlockEditorCore.Table t = "table".equals(b.kind) ? BlockEditorCore.parseTable(b.text) : null;
            if (t != null) {
                List<String> rows = new ArrayList<>();
                for (List<String> row : t.rows) rows.add(String.join(C, row));
                out.append("T").append(U).append(String.join(C, t.header)).append(U).append(String.join(C, t.align)).append(U)
                    .append(String.join(W, rows)).append(U).append(BlockEditorCore.renderTable(t)).append(R);
            }
        }
        return out.append("R").append(U).append(BlockEditorCore.renderMarkdown(blocks)).toString();
    }

    static void vector(String markdown, String want) {
        check(describe(markdown).equals(want), "codec differs from Go for " + markdown);
    }

    static void testPicturesAndTables() {
` + vectorLiterals("        vector(", ", ", ");", javaEscape) + `
        String source = "![a \\[b\\]](<x y.png>   'T')\n\na|b\n-|:-:\n1 \\| one|2|3\nlast\n\n- ![in](list.png)";
        List<BlockEditorCore.Block> blocks = BlockEditorCore.parseMarkdown(source);
        check(BlockEditorCore.renderMarkdown(blocks).equals(source), "untouched pictures and tables are stored byte for byte");
        check(!BlockEditorCore.takesText("picture") && !BlockEditorCore.takesText("table") && BlockEditorCore.takesText("quote"), "takesText");

        BlockEditorCore.Table t = BlockEditorCore.parseTable(blocks.get(1).text);
        check(t.columns() == 3 && t.rows.size() == 2 && "1 | one".equals(t.cell(1, 0)) && "last".equals(t.cell(2, 0)), "table cells");
        check("Column 2 header".equals(t.cellLabel(0, 1)) && "Row 2, column 2, b".equals(t.cellLabel(1, 1)) && "Row 3, column 3".equals(t.cellLabel(2, 2)), "cell labels");
        t.setCell(0, 2, "c | d");
        check(t.addRow(2) && t.addColumn(1) && t.columns() == 4 && t.rows.size() == 3, "add row and column");
        t.setCell(3, 0, "new");
        t.align.set(1, "right");
        check(t.deleteRow(2) && !t.deleteRow(0) && !t.deleteRow(9), "delete row keeps the header");
        check(BlockEditorCore.renderTable(t).equals("| a |  | b | c \\| d |\n| --- | ---: | :---: | --- |\n| 1 \\| one |  | 2 | 3 |\n| new |  |  |  |"), "clean table: " + BlockEditorCore.renderTable(t));
        check(t.deleteColumn(1) && t.deleteColumn(0) && t.deleteColumn(0) && !t.deleteColumn(0) && t.columns() == 1, "the last column stays");
        BlockEditorCore.Table full = BlockEditorCore.parseTable(BlockEditorCore.newTable());
        check(full != null && full.columns() == 3 && full.rows.size() == 2, "new table is 3 by 3");
        while (full.addColumn(0)) { }
        while (full.addRow(0)) { }
        check(full.columns() == BlockEditorCore.MAX_TABLE_COLUMNS && full.rows.size() + 1 == BlockEditorCore.MAX_TABLE_ROWS, "table bounds");
        check(BlockEditorCore.parseTable(BlockEditorCore.renderTable(full)) != null, "a full table is still a table");

        BlockEditorCore.Picture p = BlockEditorCore.parsePicture(blocks.get(0).text);
        check("a [b]".equals(p.alt) && "x y.png".equals(p.address) && "T".equals(p.title), "picture parts");
        check(BlockEditorCore.renderPicture(new BlockEditorCore.Picture("new ]", p.address, p.title)).equals("![new \\]](<x y.png> \"T\")"), "edited alt");

        BlockEditorCore.DocumentData doc = new BlockEditorCore.DocumentData("doc-1", "", "", "", "", false, "", "", "", false, null, null, null, null, "blu-0123");
        check(doc.canAddPictures(), "a session with an uploader takes pictures");
        check(!new BlockEditorCore.DocumentData("doc-1", "", "", "", "", true, "", "", "", false, null, null, null, null, "blu-0123").canAddPictures(), "read-only takes none");
        check(!new BlockEditorCore.DocumentData("doc-1", "", "", "", "", false, "", "", "", false, null, null, null, null, "blp-0123").canAddPictures(), "a session without uploader takes none");
        check(!new BlockEditorCore.DocumentData("doc-1", "", "", "", "", false, "", "").canAddPictures(), "no session takes none");
        try {
            new BlockEditorCore.DocumentData("doc-1", "", "", "", "", false, "", "", "", false, null, null, null, null, "https://example.test/x");
            check(false, "a URL is no picture session");
        } catch (IllegalArgumentException expected) { }

        check(BlockEditorCore.sampleSize(8000, 6000, 2048) == 4 && BlockEditorCore.sampleSize(2048, 100, 2048) == 1 && BlockEditorCore.sampleSize(2049, 100, 2048) == 2, "sample size");
        check(Arrays.equals(BlockEditorCore.fitWithin(4000, 3000, 2048), new int[] {2048, 1536}) && Arrays.equals(BlockEditorCore.fitWithin(10, 20, 2048), new int[] {10, 20}), "fit within");
        check("IMG 0042.jpg".equals(BlockEditorCore.pictureName("IMG 0042.HEIC")) && "picture.jpg".equals(BlockEditorCore.pictureName("../")) && "a b c.jpg".equals(BlockEditorCore.pictureName("a/b:c.png")) && "picture.jpg".equals(BlockEditorCore.pictureName(null)), "picture name");

        BlockEditorCore.PictureMemory<String> memory = new BlockEditorCore.PictureMemory<>(3, 100);
        java.util.Set<String> onScreen = new java.util.HashSet<>(Arrays.asList("a"));
        check(memory.put("a", "A", 10, onScreen).isEmpty() && memory.put("b", "B", 10, onScreen).isEmpty() && memory.put("c", "C", 10, onScreen).isEmpty(), "room for three");
        check("B".equals(memory.get("b")), "get");
        check(memory.put("d", "D", 10, onScreen).equals(Arrays.asList("c")) && memory.size() == 3, "the one used longest ago goes, not the one on screen");
        check(memory.put("e", "E", 85, onScreen).equals(Arrays.asList("b", "d")) && memory.bytes() == 95, "bytes are bounded too");
        memory.clear();
        check(memory.size() == 0 && memory.bytes() == 0 && memory.get("a") == null, "clear");
    }

    static void testMarkdownRoundTrip() {
        String md = "# Title\n\n## Sub\n\n### Small\n\nBody\n\n- [x] Done\n- [ ] Open\n\n- Bullet\n\n1. First\n2. Second\n\n> Quote\n\n> [!NOTE]\n> Callout\n\n` + "```" + `java\nint x = 1;\n` + "```" + `\n\n---";
        List<BlockEditorCore.Block> blocks = BlockEditorCore.parseMarkdown(md);
        check(blocks.size() == 13, "size " + blocks.size());
        check("callout".equals(blocks.get(10).kind) && "Callout".equals(blocks.get(10).text), "callout");
        check("code".equals(blocks.get(11).kind) && "java".equals(blocks.get(11).language), "code");
        String rendered = BlockEditorCore.renderMarkdown(blocks);
        check(md.equals(rendered), "round-trip mismatch:\n" + rendered);

        List<BlockEditorCore.Block> edge = new ArrayList<>();
        edge.add(new BlockEditorCore.Block("heading1", "", false, ""));
        edge.add(new BlockEditorCore.Block("heading2", "", false, ""));
        edge.add(new BlockEditorCore.Block("heading3", "", false, ""));
        edge.add(new BlockEditorCore.Block("bullet", "", false, ""));
        edge.add(new BlockEditorCore.Block("numbered", "", false, ""));
        edge.add(new BlockEditorCore.Block("code", "a\n` + "```" + `java\nb\n` + "```" + `", false, "md"));
        String edgeMD = BlockEditorCore.renderMarkdown(edge);
        List<BlockEditorCore.Block> edgeParsed = BlockEditorCore.parseMarkdown(edgeMD);
        check(edgeParsed.size() == edge.size(), "edge size " + edgeParsed.size());
        for (int i = 0; i < edge.size(); i++) {
            check(edge.get(i).kind.equals(edgeParsed.get(i).kind), "edge kind " + i);
            check(edge.get(i).text.equals(edgeParsed.get(i).text), "edge text " + i);
            check(edge.get(i).language.equals(edgeParsed.get(i).language), "edge lang " + i);
        }

        StringBuilder huge = new StringBuilder();
        for (int i = 0; i < BlockEditorCore.MAX_BLOCKS + 50; i++) huge.append("- item\n");
        check(BlockEditorCore.parseMarkdown(huge.toString()).size() == BlockEditorCore.MAX_BLOCKS, "default cap MAX_BLOCKS");
        check(BlockEditorCore.parseMarkdown(huge.toString(), BlockEditorCore.MAX_BLOCKS + 1).size() == BlockEditorCore.MAX_BLOCKS + 1, "over-limit detect");
    }

    static void testDocumentValidation() {
        BlockEditorCore.DocumentData valid = new BlockEditorCore.DocumentData(
            "doc-1", "Title", "", "", "Hello", false, "", "blk-0123456789abcdef"
        );
        check(valid.canSave(), "valid canSave");

        BlockEditorCore.DocumentData noSession = new BlockEditorCore.DocumentData(
            "doc-2", "Title", "", "", "Hello", false, "", ""
        );
        check(!noSession.canSave(), "empty session cannot save");

        BlockEditorCore.DocumentData readOnly = new BlockEditorCore.DocumentData(
            "doc-3", "Title", "", "", "Hello", true, "", "blk-1234"
        );
        check(!readOnly.canSave(), "readOnly cannot save");

        String[][] badCases = {
            {"", "blk-1234"},
            {"../bad", "blk-1234"},
            {".", "blk-1234"},
            {"..", "blk-1234"},
            {"doc-1", "https://example.com/save"},
            {"doc-1", "blk-"},
            {"doc-1", "blk-../bad"},
            {"doc-1", "not-blk"}
        };
        for (String[] tc : badCases) {
            boolean threw = false;
            try {
                new BlockEditorCore.DocumentData(tc[0], "", "", "", "", false, "", tc[1]);
            } catch (IllegalArgumentException expected) {
                threw = true;
            }
            check(threw, "expected reject for id=" + tc[0] + " session=" + tc[1]);
        }

        // parseSaveOk strict JSON parsing (including spoofed error string).
        check(BlockEditorCore.parseSaveOk("{\"ok\":true}"), "ok true");
        check(!BlockEditorCore.parseSaveOk("{\"ok\":false,\"error\":\"\\\"ok\\\":true\"}"), "spoofed ok in error rejected");
        check(!BlockEditorCore.parseSaveOk("not-json"), "invalid json rejected");
        check(!BlockEditorCore.parseSaveOk(null), "null rejected");
    }

    static void testEnterSplitPreservation() {
        // 1. Editing a paragraph that already has a soft newline ("line one\nline two") must NOT split!
        List<BlockEditorCore.Block> blocks = new ArrayList<>();
        blocks.add(new BlockEditorCore.Block("paragraph", "line one\nline two", false, ""));
        String edited = "line one\nline two!";
        BlockEditorCore.EnterEditResult r1 = BlockEditorCore.applyInsertedText(blocks, 0, edited, edited.length() - 1, 1);
        check(!r1.handled, "appending char must not split pre-existing soft newline");
        check(blocks.size() == 1, "still 1 block");

        // Deleting chars (insertCount == 0) must NOT split!
        BlockEditorCore.EnterEditResult rDel = BlockEditorCore.applyInsertedText(blocks, 0, "line one\nline tw", 16, 0);
        check(!rDel.handled, "deletion must not split pre-existing soft newline");
        check(blocks.size() == 1, "still 1 block after delete");

        // 2. Inserting a newline at index 8 splits into two paragraphs at that exact newline.
        BlockEditorCore.EnterEditResult rSplit = BlockEditorCore.applyInsertedText(blocks, 0, "line one\nline two", 8, 1);
        check(rSplit.handled, "inserted newline splits paragraph");
        check(blocks.size() == 2, "now 2 blocks");
        check("line one".equals(blocks.get(0).text), "before text");
        check("line two".equals(blocks.get(1).text), "after text");
        check(rSplit.focusIndex == 1 && rSplit.cursorPosition == 0, "focus moved to new block");

        // 3. Code blocks never split on inserted newline.
        List<BlockEditorCore.Block> codeBlocks = new ArrayList<>();
        codeBlocks.add(new BlockEditorCore.Block("code", "a\nb", false, "java"));
        BlockEditorCore.EnterEditResult rCode = BlockEditorCore.applyInsertedText(codeBlocks, 0, "a\nb", 1, 1);
        check(!rCode.handled && codeBlocks.size() == 1, "code block never splits");

        // 4. Empty non-paragraph converts to paragraph on Enter.
        List<BlockEditorCore.Block> headingBlocks = new ArrayList<>();
        headingBlocks.add(new BlockEditorCore.Block("heading1", "", false, ""));
        BlockEditorCore.EnterEditResult rEmpty = BlockEditorCore.applyInsertedText(headingBlocks, 0, "\n", 0, 1);
        check(rEmpty.handled && "paragraph".equals(headingBlocks.get(0).kind) && headingBlocks.size() == 1, "empty heading converts to paragraph");

        // 5. At MAX_BLOCKS, inserting a newline NEVER drops trailing text!
        List<BlockEditorCore.Block> full = new ArrayList<>(BlockEditorCore.MAX_BLOCKS);
        for (int i = 0; i < BlockEditorCore.MAX_BLOCKS; i++) {
            full.add(new BlockEditorCore.Block("paragraph", "p" + i, false, ""));
        }
        full.get(0).text = "HelloWorld";
        BlockEditorCore.EnterEditResult rFull = BlockEditorCore.applyInsertedText(full, 0, "Hello\nWorld", 5, 1);
        check(rFull.handled, "MAX_BLOCKS enter handled");
        check(full.size() == BlockEditorCore.MAX_BLOCKS, "block count stays capped");
        check(full.get(0).text.contains("Hello") && full.get(0).text.contains("World"), "trailing text preserved at MAX_BLOCKS: " + full.get(0).text);
    }

    static void testSaveCoordinator() {
        Deque<Runnable> workQueue = new ArrayDeque<>();
        Deque<Runnable> mainQueue = new ArrayDeque<>();
        List<String> saves = new ArrayList<>();
        List<String> cancels = new ArrayList<>();
        List<String> leaves = new ArrayList<>();
        final String[] nextResponse = {"{\"ok\":true}"};

        BlockEditorCore.Bridge mockBridge = new BlockEditorCore.Bridge() {
            @Override public String save(String session, String revision, String title, String markdown) {
                saves.add(session + "|" + revision + "|" + title + "|" + markdown);
                return nextResponse[0];
            }
            @Override public String leave(String session, String revision, String title, String markdown) {
                leaves.add(session + "|" + revision + "|" + title + "|" + markdown);
                return "{\"ok\":true}";
            }
            @Override public void cancel(String session) {
                cancels.add(session);
            }
        };

        BlockEditorCore.SaveCoordinator coord = new BlockEditorCore.SaveCoordinator(mockBridge, workQueue::add, mainQueue::add);
        List<String> results = new ArrayList<>();
        BlockEditorCore.SaveCallback cb = new BlockEditorCore.SaveCallback() {
            @Override public void onSavingChanged(boolean saving) {}
            @Override public void onFinished(boolean ok, String t, String m, String r) {
                results.add((ok ? "OK:" : "ERR:") + t + ":" + m + (r.isEmpty() ? "" : ":" + r));
            }
        };

        // Guarded attempts.
        check(!coord.startSave(true, "blk-1", "r1", "T", "M", cb), "readOnly blocked");
        check(!coord.startSave(false, "", "r1", "T", "M", cb), "empty session blocked");
        check(!coord.startSave(false, "bad", "r1", "T", "M", cb), "invalid session blocked");
        check(saves.isEmpty(), "no saves invoked");

        // Save success + duplicate guard.
        check(coord.startSave(false, "blk-s1", "r1", "Title1", "M1", cb), "save 1 started");
        check(coord.isSaving(), "isSaving true");
        check(!coord.startSave(false, "blk-s1", "r1", "Title1", "M1", cb), "duplicate save blocked");
        check(workQueue.size() == 1, "only 1 background task queued");
        workQueue.removeFirst().run();
        mainQueue.removeFirst().run();
        check(!coord.isSaving(), "isSaving false after completion");
        check(results.size() == 1 && "OK:Title1:M1".equals(results.get(0)), "save 1 succeeded");

        // Save error.
        nextResponse[0] = "{\"ok\":false,\"error\":\"nope\"}";
        check(coord.startSave(false, "blk-s2", "r1", "Title2", "M2", cb), "save 2 started");
        workQueue.removeFirst().run();
        mainQueue.removeFirst().run();
        check(results.size() == 2 && "ERR:Title2:M2".equals(results.get(1)), "save 2 failed cleanly");

        // Cancel in-flight save notifies bridge.cancel and generation-fences stale completion.
        nextResponse[0] = "{\"ok\":true}";
        check(coord.startSave(false, "blk-s3", "r1", "Title3", "M3", cb), "save 3 started");
        workQueue.removeFirst().run();
        coord.cancelInFlightSave();
        check(!coord.isSaving(), "cancel clears isSaving");
        check(cancels.size() == 1 && "blk-s3".equals(cancels.get(0)), "cancel called bridge.cancel");
        mainQueue.removeFirst().run();
        check(results.size() == 2, "stale response dropped by generation fence");

        // Dispose cancels active save and blocks future saves.
        check(coord.startSave(false, "blk-s4", "r1", "Title4", "M4", cb), "save 4 started");
        coord.dispose();
        check(cancels.size() == 2 && "blk-s4".equals(cancels.get(1)), "dispose called bridge.cancel");
        check(!coord.startSave(false, "blk-s5", "r1", "Title5", "M5", cb), "disposed blocks save");

        // A closing editor hands over its text once, after a save in flight.
        workQueue.clear();
        mainQueue.clear();
        coord = new BlockEditorCore.SaveCoordinator(mockBridge, workQueue::add, mainQueue::add);
        coord.leave("blk-l1", "r1", "T", "Unsaved");
        coord.dispose();
        workQueue.removeFirst().run();
        check(leaves.equals(Arrays.asList("blk-l1|r1|T|Unsaved")), "unsaved text is saved on leaving");

        for (String after : new String[] {"Sent", "Sent and more"}) {
            leaves.clear();
            coord = new BlockEditorCore.SaveCoordinator(mockBridge, workQueue::add, mainQueue::add);
            nextResponse[0] = "{\"ok\":true,\"revision\":\"r2\"}";
            check(coord.startSave(false, "blk-l2", "r1", "T", "Sent", cb), "save before leaving started");
            coord.leave("blk-l2", "r1", "T", after);
            coord.dispose();
            check(workQueue.size() == 1 && leaves.isEmpty(), "leaving waits for the save in flight");
            workQueue.removeFirst().run();
            check(cancels.size() == 2, "leaving does not cancel the save");
            check(leaves.equals("Sent".equals(after) ? Collections.emptyList() : Arrays.asList("blk-l2|r2|T|Sent and more")), "only text the save missed is saved: " + leaves);
        }
        leaves.clear();
        coord = new BlockEditorCore.SaveCoordinator(mockBridge, workQueue::add, mainQueue::add);
        nextResponse[0] = "{\"ok\":false}";
        coord.startSave(false, "blk-l3", "r1", "T", "Sent", cb);
        coord.leave("blk-l3", "r1", "T", "Sent");
        workQueue.removeFirst().run();
        check(leaves.equals(Arrays.asList("blk-l3|r1|T|Sent")), "a failed save is handed over again");

        // Closing after Go stored a save, before the editor heard of it.
        nextResponse[0] = "{\"ok\":true,\"revision\":\"r2\"}";
        for (String after : new String[] {"Sent", "Sent and more"}) {
            leaves.clear();
            coord = new BlockEditorCore.SaveCoordinator(mockBridge, workQueue::add, mainQueue::add);
            coord.startSave(false, "blk-l4", "r1", "T", "Sent", cb);
            workQueue.removeFirst().run();
            coord.leave("blk-l4", "r1", "T", after);
            workQueue.removeFirst().run();
            check(leaves.equals("Sent".equals(after) ? Collections.emptyList() : Arrays.asList("blk-l4|r2|T|Sent and more")), "a stored save is known to the last one: " + leaves);
        }

        // Two documents leave during the first one's slow save.
        leaves.clear();
        coord = new BlockEditorCore.SaveCoordinator(mockBridge, workQueue::add, mainQueue::add);
        coord.startSave(false, "blk-a", "a1", "A", "Sent", cb);
        coord.leave("blk-a", "a1", "A", "Last");
        Runnable slow = workQueue.removeFirst();
        check(coord.startSave(false, "blk-b", "b1", "B", "Sent", cb), "the second document saves");
        workQueue.removeFirst().run();
        coord.leave("blk-b", "b1", "B", "Last");
        workQueue.removeFirst().run();
        slow.run();
        check(leaves.equals(Arrays.asList("blk-b|r2|B|Last", "blk-a|r2|A|Last")), "each document keeps its own last text: " + leaves);
    }

    static void testUnsureSaves() {
        BlockEditorCore.TextBase base = new BlockEditorCore.TextBase();
        base.open("T", "Theirs", "r1");
        base.restored();
        check(!base.offer("T", "Theirs", "r2", "T", "Mine", true) && base.waiting && "r1".equals(base.revision), "a draft keeps the revision it started from");
        check(!base.offer("T", "Theirs", "r2", "T", "Theirs", false) && "r2".equals(base.revision), "until the text is the stored one again");
        base.open("T", "Theirs", "r1");
        base.restored();
        base.saved("T", "Mine", "r2");
        check(!base.offer("T", "Mine", "r3", "T", "Mine too", true) && "r3".equals(base.revision), "or is saved");

        base.open("T", "One", "r1");
        String id = base.id;
        base.saving("T ", "One two");
        base.stopSaving();
        base.failed();
        check(id.equals(base.id), "every try names the same start");
        check(!base.offer("T", "One two", "r2", "T", "One two three", true) && !base.waiting && "r2".equals(base.revision), "text stored without an answer is recognized");
        check(!id.equals(base.id), "a new revision has a new ID");

        base.open("T", "One", "r1");
        base.saving("T", "Mine");
        base.saved("T", "Mine", "r2");
        check(!base.offer("T", "Mine\n\nTheirs", "r2", "T", "Mine and more", true) && base.waiting && "r1".equals(base.revision), "text the app changed while storing it is not replaced");
        base.open("T", "One", "r1");
        base.saved("T", "Mine", "r2");
        base.offer("T", "Mine", "r2", "T", "Mine", false);
        check(!base.offer("T", "Mine", "r2", "T", "Mine and more", true) && !base.waiting && "r2".equals(base.revision), "confirmed text is saved over");

        base.open("T", "One", "");
        base.failed();
        check(!base.offer("T", "Theirs", "", "T", "Mine", true) && base.waiting, "without a revision a new try waits for the person");
        base.saved("T", "Mine", "");
        check(!base.waiting, "who can still save");

        // A failed save may have been stored, so going back to the old text is a change.
        base.open("T", "One", "r1");
        check(!base.isDirty("T ", "One") && base.isDirty("T", "One two"), "only another text is a change");
        base.saving("T", "One two");
        base.failed();
        base.stopSaving();
        check(base.isDirty("T", "One"), "but not after a failed save");
        base.offer("T", "One", "r1", "T", "One", true);
        check(base.isDirty("T", "One"), "nor after a refresh from before it");
        base.offer("T", "Theirs", "r2", "T", "One", true);
        check(base.waiting && !base.isDirty("T", "One"), "unless newer text waits");
        check(base.offer("T", "Theirs", "r2", "T", "One", false) && !base.isDirty("T", "Theirs"), "which then shows");
        base.open("T", "One", "");
        base.saving("T", "One two");
        base.failed();
        base.stopSaving();
        base.offer("T", "One two", "", "T", "One two", true);
        check(!base.isDirty("T", "One two"), "text the app sends was stored");

        // The number of a save grows, also across editors.
        String[] first = base.saveID().split("\\.");
        String[] second = new BlockEditorCore.TextBase().saveID().split("\\.");
        check(first[0].equals(base.id) && Long.parseLong(first[1]) < Long.parseLong(second[1]), "saves are numbered");

        BlockEditorCore.DocumentData doc = shared("r1", "One");
        BlockEditorCore.Memory memory = BlockEditorCore.Memory.of(doc);
        check(memory == BlockEditorCore.Memory.of(shared("r2", "Two")) && memory.current(doc, true) == doc, "a document has one memory");
        memory.saved(new BlockEditorCore.Leaving("blk-mem.a", "r1", "T", "Two"), "r2");
        memory.saved(new BlockEditorCore.Leaving("blk-mem.b", "r2", "T", "Three"), "r3");
        for (String old : new String[] {"r1", "r2"}) {
            BlockEditorCore.DocumentData now = memory.current(shared(old, "One"), true);
            check("Three".equals(now.markdown) && "r3".equals(now.revision), "an old document shows the last save");
        }
        check("Theirs".equals(memory.current(shared("r4", "Theirs"), true).markdown), "a newer one is shown");

        // The answer to an earlier save can arrive after that of a later one.
        BlockEditorCore.Memory late = BlockEditorCore.Memory.of(new BlockEditorCore.DocumentData("late", "T", "", "", "One", false, "", "blk-mem", "r1", true, null, null, null, null));
        late.saved(new BlockEditorCore.Leaving("blk-mem.b.10", "r2", "T", "Three"), "r3");
        late.saved(new BlockEditorCore.Leaving("blk-mem.a.9", "r1", "T", "Two"), "r2");
        for (String old : new String[] {"r1", "r2", "r3"}) {
            check("r3".equals(late.current(shared(old, "One"), true).revision), "the later save stays the latest, from " + old);
        }
        late.saved(new BlockEditorCore.Leaving("blk-mem.b.11", "r3", "T", "Four"), "r4");
        check("Four".equals(late.current(shared("r3", "Three"), true).markdown), "the next save is remembered");
        late.saved(new BlockEditorCore.Leaving("blk-mem.b.8", "r3", "T", "Early"), "r3b");
        check("Four".equals(late.current(shared("r3b", "Early"), true).markdown), "saves of one base are stored in order");
        late.saved(new BlockEditorCore.Leaving("blk-mem.c.7", "r3", "T", "Other"), "r5");
        check("Other".equals(late.current(shared("r5", "Other"), true).markdown), "those of two may not be");

        // The last text of an editor waits for the next one until a handler got it.
        java.util.ArrayDeque<Runnable> work = new java.util.ArrayDeque<>();
        String[] answer = {"{\"ok\":false,\"error\":\"invalid title\",\"unhandled\":true}"};
        BlockEditorCore.SaveCoordinator coord = new BlockEditorCore.SaveCoordinator(new BlockEditorCore.Bridge() {
            @Override public String save(String session, String revision, String title, String markdown) { return answer[0]; }
            @Override public String leave(String session, String revision, String title, String markdown) { return answer[0]; }
            @Override public void cancel(String session) {}
        }, work::add, Runnable::run);
        coord.remember(memory);
        coord.leave("blk-mem.c.4", "r3", "T", "Last");
        work.removeFirst().run();
        base.open("T", "Three", "r3");
        BlockEditorCore.Leaving left = memory.take();
        check(left != null && "Last".equals(left.markdown) && memory.take() == null, "the next editor gets it once");
        base.takeOver(left);
        check("c".equals(base.id) && "r3".equals(base.revision) && !base.waiting, "and goes on from there");
        check(base.isDirty("T", "Three"), "its text may have been stored");
        check(BlockEditorCore.Memory.of(new BlockEditorCore.DocumentData("d", "T", "", "", "One", false, "", "blk-other", "r1", true, null, null, null, null)) != memory, "another session has its own memory");
        base.open("T", "Theirs", "r9");
        base.takeOver(left);
        check(base.waiting && "r3".equals(base.revision), "also beside newer text");
        for (String handled : new String[] {"{\"ok\":false,\"error\":\"changed\"}", "{\"ok\":true,\"revision\":\"r5\"}"}) {
            answer[0] = handled;
            coord.leave("blk-mem.c", "r3", "T", "Last");
            work.removeFirst().run();
            check(memory.take() == null, "text a handler got is not kept: " + handled);
        }
        check("Last".equals(memory.current(shared("r3", "Three"), true).markdown), "a last save is remembered");
    }

    static BlockEditorCore.DocumentData shared(String revision, String markdown) {
        return new BlockEditorCore.DocumentData("d", "T", "", "", markdown, false, "", "blk-mem", revision, true, null, null, null, null);
    }

    static void testShownTokens() {
        List<BlockEditorCore.Token> known = Arrays.asList(
            new BlockEditorCore.Token("@Al", "[@Al](/p/1)", ""), new BlockEditorCore.Token("ENG-1", "[ENG-1](/t/1)", "#FF0000"));
        String stored = "Hi [@Al](/p/1), see [ENG-1](/t/1)[@Al](/p/1)!";
        BlockEditorCore.ShownText shown = new BlockEditorCore.ShownText(stored, known);
        check("Hi @Al, see ENG-1@Al!".equals(shown.text.toString()), "labels are shown: " + shown.text);
        List<int[]> bounds = new ArrayList<>();
        List<String> wires = new ArrayList<>();
        for (int i = 0; i < shown.tokens.size(); i++) {
            bounds.add(new int[] {shown.starts.get(i), shown.starts.get(i) + shown.tokens.get(i).label.length()});
            wires.add(shown.tokens.get(i).text);
        }
        check(stored.equals(BlockEditorCore.serializeTokenizedText(shown.text.toString(), bounds, wires)), "links are saved unchanged");
        check(shown.offset(3) == 3 && shown.offset(5) == 6 && shown.offset(stored.indexOf(',')) == 6, "offsets around a link");
        check(shown.offset(stored.length()) == shown.text.length(), "the end stays the end");
        check(new BlockEditorCore.ShownText("[@Al](/p/2)", known).tokens.isEmpty(), "other links stay as they are");
        List<BlockEditorCore.Token> many = new ArrayList<>();
        StringBuilder text = new StringBuilder();
        for (int i = 0; i < 5000; i++) text.append("[a](/0) ");
        for (int i = 0; i < 500; i++) {
            many.add(new BlockEditorCore.Token("a" + i, "[a](/" + i + ")", ""));
            text.append("[a](/").append(i).append(") ");
        }
        long began = System.nanoTime();
        check(new BlockEditorCore.ShownText(text.toString(), many).tokens.size() == 5500, "every link is shown");
        check(System.nanoTime() - began < 3_000_000_000L, "a long text with many links is not searched over and over");
    }

    static void testAutoSave() {
        BlockEditorCore.AutoSave auto = new BlockEditorCore.AutoSave();
        check(auto.changed("T", "One", false) && !auto.changed("T", "One", false), "one timer for one text");
        check(auto.changed("T", "Two", false) && auto.changed("T 2", "Two", false), "every change restarts it");
        auto.retry();
        check(!auto.changed("T 2", "Two", false), "a refresh does not restart it");
        auto.finished(false);
        check(!auto.changed("T 2", "Two", false) && auto.changed("T 2", "Three", false), "failed text waits for a change");
        auto.retry();
        check(auto.changed("T 2", "Three", false), "or for a refresh");
        check(!auto.changed("T 2", "Four", true), "refused text waits for the newer version");
        check(auto.mayTry(false) && !auto.mayTry(true), "refused text is not tried again by itself");
        auto.finished(true);
        check(auto.changed("T 2", "Four", true), "a save clears it");
        StringBuilder waits = new StringBuilder();
        for (int i = 0; i < 6; i++) {
            auto.finished(false);
            check(auto.firstFailure() == (i == 0), "only the first failure is announced");
            waits.append(auto.retryDelayMillis() / 1000).append(' ');
        }
        check(waits.toString().equals("5 10 20 40 60 60 "), "the waits get longer, got " + waits);
        auto.pressed();
        auto.finished(false);
        check(auto.retryDelayMillis() == 5000 && auto.firstFailure(), "pressing Save starts over");
    }

    static void testTextBase() {
        BlockEditorCore.TextBase base = new BlockEditorCore.TextBase();
        base.set("T", "One", "r1");
        check(base.offer("T", "Two", "r2", "T", "One", false) && "r2".equals(base.revision), "clean editor shows newer text");
        check(!base.offer("T", "Three", "r3", "T", "Mine", true) && base.waiting && "r2".equals(base.revision), "unsaved text keeps its revision");
        check(!base.offer("T", "Two", "r4", "T", "Mine", true) && !base.waiting && "r4".equals(base.revision), "same text moves the revision");
        base.saved("T", "Mine", "r5");
        check("r5".equals(base.revision) && "Mine".equals(base.markdown), "a save moves the revision");
        base.saved("T", "Mine 2", "");
        check("r5".equals(base.revision), "a save without a revision keeps it");
        check(!base.offer("T", "Landed", "r6", "T", "Landed", true) && "r6".equals(base.revision), "a save that landed is recognized");
        check(!base.offer("T", "Other", "", "T", "Mine", true) && !base.waiting, "no revisions, no notice");
        base.offer("T", "Older", "r7", "T", "Mine", true);
        base.saving();
        base.offer("T", "Older", "r7", "T", "Mine", true);
        check(!base.saved("T", "Mine", "r8") && !base.waiting, "a save replaces the text it was warned about");
        base.saving();
        base.offer("T", "Newest", "r9", "T", "Mine", true);
        check(base.saved("T", "Mine", "r8"), "text that arrived during a save is offered again");
        check(base.offer("T", "Newest", "r9", "T", "Mine", false) && "r9".equals(base.revision), "waiting text shows once nothing holds it");
        base.saving();
        base.offer("T", "Sent", "r10", "T", "Sent and more", true);
        check(!base.saved("T", "Sent", "r10") && !base.waiting, "a save's own text is not newer");
        base.saving();
        base.offer("T", "Sent", "r12", "T", "Mine", true);
        check("r10".equals(base.revision) && base.saved("T", "Mine", "r11"), "a save undone elsewhere is offered again");
        check(base.offer("T", "Sent", "r12", "T", "Mine", false) && "r12".equals(base.revision), "a save undone elsewhere is shown");
        base.saving();
        base.offer("T", "Mine", "r14", "T", "Mine", true);
        check(base.saved("T", "Mine", "r13") && !base.offer("T", "Mine", "r14", "T", "Mine", false) && "r14".equals(base.revision), "a late answer keeps the newer revision");
        base.saving();
        check(!base.stopSaving(), "a failed save with no refresh offers nothing");
        base.saving();
        base.offer("T", "Else", "r15", "T", "Mine", true);
        check(base.stopSaving() && !base.stopSaving(), "a refresh during a failed save is offered again once");

        testUnsureSaves();

        List<BlockEditorCore.Block> typing = BlockEditorCore.parseMarkdown("One\n\nTwo");
        typing.get(1).text = "Two ";
        List<BlockEditorCore.Block> got = BlockEditorCore.TextBase.keep(typing, BlockEditorCore.parseMarkdown("Zero\n\nOne\n\nTwo"), 1);
        check(got.size() == 3 && got.get(2) == typing.get(1), "a space after the last word stays");
        got = BlockEditorCore.TextBase.keep(typing, BlockEditorCore.parseMarkdown("One\n\nOh Two"), 1);
        check("Oh Two ".equals(got.get(1).text), "also when its paragraph changed");
        typing.get(1).text = "Two\n";
        got = BlockEditorCore.TextBase.keep(typing, BlockEditorCore.parseMarkdown("Zero\n\nOne\n\nTwo"), 1);
        check(got.size() == 3 && got.get(2) == typing.get(1), "a line break after the last word stays too");
        for (String[] c : new String[][] {{"One\n\nTwo", " One"}, {"# Big\n\nEnd", "Big "}, {"- [ ] Milk\n- [ ] Eggs", "Milk "}, {"> A\n> B\n\nEnd", "A \nB"}, {"Mid\n\nEnd", "Mid\n"}}) {
            List<BlockEditorCore.Block> mid = BlockEditorCore.parseMarkdown(c[0]);
            mid.get(0).text = c[1];
            check(BlockEditorCore.renderMarkdown(mid).equals(c[0]), "outer spaces are not stored: " + c[1]);
            got = BlockEditorCore.TextBase.keep(mid, BlockEditorCore.parseMarkdown("Zero\n\n" + c[0]), 0);
            check(got.get(1) == mid.get(0), "the block being typed in keeps them: " + c[1]);
        }
        List<BlockEditorCore.Block> broken = BlockEditorCore.parseMarkdown("One");
        broken.get(0).text = "One\n";
        got = BlockEditorCore.TextBase.keep(broken, BlockEditorCore.parseMarkdown("> One"), 0);
        check(BlockEditorCore.renderMarkdown(got).equals("> One"), "a refresh alone changes nothing stored");
        broken = BlockEditorCore.parseMarkdown("One\n\nTwo");
        broken.add(1, new BlockEditorCore.Block("paragraph", "", false, ""));
        got = BlockEditorCore.TextBase.keep(broken, BlockEditorCore.parseMarkdown("1. One\n2. Two"), 1);
        check(BlockEditorCore.renderMarkdown(got).equals("1. One\n2. Two") && got.indexOf(broken.get(1)) == 2, "nor the numbers of a list");
        BlockEditorCore.Block quote = new BlockEditorCore.Block("quote", "One \nTwo", false, "");
        check(BlockEditorCore.TextBase.withTypedSpaces("One\nTwo more", quote).equals("One \nTwo more"), "a space inside a quote stays when another line changed");
        check(BlockEditorCore.TextBase.withTypedSpaces("Zero\nOne\nTwo", quote).equals("Zero\nOne \nTwo"), "also when its line moved");
        StringBuilder plain = new StringBuilder("Line");
        StringBuilder spaced = new StringBuilder("Line");
        for (int i = 0; i < 20000; i++) {
            plain.append("\nLine ").append(i);
            spaced.append(" \nLine ").append(i);
        }
        long began = System.nanoTime();
        String kept = BlockEditorCore.TextBase.withTypedSpaces(plain + "\nmore", new BlockEditorCore.Block("quote", spaced.toString(), false, ""));
        check(kept.equals(spaced + "\nmore"), "every line of a long quote keeps its space");
        check(System.nanoTime() - began < 5_000_000_000L, "a long quote is not searched once for every line");
        check(BlockEditorCore.TextBase.withOuterSpaces("One more", " One\n").equals(" One more\n"), "also around newer words");
        check(BlockEditorCore.TextBase.withOuterSpaces("New", "  ").equals("New"), "but not from an empty text");
        typing.get(1).text = "Two ";
        got = BlockEditorCore.TextBase.keep(typing, BlockEditorCore.parseMarkdown("One"), 1);
        check(got.size() == 2 && got.get(0) == typing.get(0) && got.get(1).text.isEmpty(), "a deleted paragraph leaves an empty one to type in");
        check(BlockEditorCore.TextBase.follow(1, typing, got) == 1, "and the cursor is there");
        for (String[] c : new String[][] {{"New\n\nQQAB", "1", "QQAB "}, {"ABQQ\n\nNew", "0", "ABQQ "}, {"New\n\na AB c", "1", "a AB c "}, {"some AB more", "0", ""}, {"someABmore", "0", ""}, {"New", "0", ""}, {"1. New\n2. Newer", "0", ""}}) {
            List<BlockEditorCore.Block> mine = BlockEditorCore.parseMarkdown("AB");
            mine.get(0).text = "AB ";
            got = BlockEditorCore.TextBase.keep(mine, BlockEditorCore.parseMarkdown(c[0]), 0);
            int at = BlockEditorCore.TextBase.follow(0, mine, got);
            check(at == Integer.parseInt(c[1]) && c[2].equals(got.get(at).text), "typing goes on in the same paragraph of " + c[0] + ", got " + at);
            check(BlockEditorCore.renderMarkdown(got).equals(c[0]), "which changes nothing stored in " + c[0]);
        }
        for (String[] c : new String[][] {` + cursorMoveLiterals("{", "}") + `}) {
            List<BlockEditorCore.Block> mine = new ArrayList<>();
            mine.add(new BlockEditorCore.Block("paragraph", c[0].replace("|", ""), false, ""));
            got = BlockEditorCore.TextBase.keep(mine, BlockEditorCore.parseMarkdown(c[1]), 0);
            String shown = got.get(BlockEditorCore.TextBase.follow(0, mine, got)).text;
            int at = BlockEditorCore.TextBase.follow(c[0].indexOf('|'), mine.get(0).text, shown);
            shown = shown.substring(0, at) + "|" + shown.substring(at);
            check(shown.equals(c[2]), "the cursor of " + c[0] + " in " + c[1] + " is at " + shown);
        }
        got = BlockEditorCore.TextBase.keep(BlockEditorCore.parseMarkdown("Team plan"), BlockEditorCore.parseMarkdown("Tour of duty"), 0);
        check(got.size() == 2 && got.get(0).text.isEmpty(), "one letter in common does not make it the same paragraph");
        List<BlockEditorCore.Block> list = BlockEditorCore.parseMarkdown("1. One\n2. AB\n3. Three");
        got = BlockEditorCore.TextBase.keep(list, BlockEditorCore.parseMarkdown("1. One\n2. Three"), 1);
        check(got.size() == 3 && BlockEditorCore.TextBase.follow(1, list, got) == 2, "an empty paragraph does not split a list");
        BlockEditorCore.Block empty = new BlockEditorCore.Block("paragraph", "", false, "");
        typing = BlockEditorCore.parseMarkdown("One\n\nTwo\n\nThree");
        typing.add(2, empty);
        String[][] placed = {{"Zero\n\nOne\n\nTwo\n\nThree", "3"}, {"One\n\nTwo more\n\nThree", "2"}, {"One\n\nThree", "1"}, {"Two", "1"}, {"Three", "0"}, {"", "0"}};
        for (String[] c : placed) {
            got = BlockEditorCore.TextBase.keep(typing, BlockEditorCore.parseMarkdown(c[0]), 2);
            check(got.indexOf(empty) == Integer.parseInt(c[1]), "a new empty paragraph stays in " + c[0] + ", got " + got.indexOf(empty));
        }
        got = BlockEditorCore.TextBase.keep(new ArrayList<>(java.util.Arrays.asList(empty)), BlockEditorCore.parseMarkdown("One"), 0);
        check(got.size() == 1 && "One".equals(got.get(0).text), "an empty document takes the text");

        List<BlockEditorCore.Block> old = BlockEditorCore.parseMarkdown("One\n\nTwo");
        List<BlockEditorCore.Block> next = BlockEditorCore.parseMarkdown("Zero\n\nOne\n\nTwo");
        next = BlockEditorCore.TextBase.keep(old, next);
        check(next.get(1) == old.get(0) && next.get(2) == old.get(1) && next.size() == 3, "unchanged blocks are kept");
        check(BlockEditorCore.TextBase.follow(1, old, next) == 2, "follows its block");
        for (String[] c : new String[][] {{"- [ ] Milk", "- [x] Milk"}, {"- Milk", "- [ ] Milk"}, {"# Milk", "## Milk"}, {"\u0060\u0060\u0060go\nx\n\u0060\u0060\u0060", "\u0060\u0060\u0060js\nx\n\u0060\u0060\u0060"}}) {
            String taken = BlockEditorCore.renderMarkdown(BlockEditorCore.TextBase.keep(BlockEditorCore.parseMarkdown(c[0]), BlockEditorCore.parseMarkdown(c[1]), 0));
            check(c[1].equals(taken), "takes " + c[1] + ", got " + taken);
        }
        List<BlockEditorCore.Block> edited = BlockEditorCore.TextBase.keep(old, BlockEditorCore.parseMarkdown("Zero\n\nOne\n\nTwo more\n\nEnd"));
        check(edited.get(1) == old.get(0) && BlockEditorCore.TextBase.follow(1, old, edited) == 2, "a changed block is found by the one above it");
        check(BlockEditorCore.TextBase.follow(1, old, BlockEditorCore.TextBase.keep(old, BlockEditorCore.parseMarkdown("One\n\n---\n\nThree"))) != 1, "a divider takes no text");
        check(BlockEditorCore.TextBase.follow(1, old, BlockEditorCore.parseMarkdown("Gone")) == 0, "stays in range");
        check(BlockEditorCore.TextBase.follow(-1, old, next) == -1, "no block");
        check(BlockEditorCore.TextBase.follow(3, "One", "One two") == 3 && BlockEditorCore.TextBase.follow(3, "One", "Zero One") == 8
            && BlockEditorCore.TextBase.follow(5, "One two", "One, two") == 6, "an offset follows its word");
        check(BlockEditorCore.TextBase.follow(2, "\uD83D\uDC4D\uD83D\uDC4E", "\uD83D\uDC4E") == 0
            && BlockEditorCore.TextBase.follow(3, "a\uD83D\uDC4D", "a\uD83D\uDC4Eb") != 2
            && BlockEditorCore.TextBase.follow(1, "ab", "\uD83D\uDC4D") == 0, "never inside an emoji");
        check(BlockEditorCore.TextBase.follow(2, "One", "") == 0 && BlockEditorCore.TextBase.follow(6, "One two three", "One 2 three") == 5
            && BlockEditorCore.TextBase.follow(2, "aa", "aaa") == 2, "and stays in range");
        check("r7".equals(BlockEditorCore.parseSaveRevision("{\"ok\":true,\"revision\":\"r7\"}")), "revision parsed");
        check("".equals(BlockEditorCore.parseSaveRevision("{\"ok\":false,\"error\":\"\\\"revision\\\":\\\"x\\\"\"}")), "error text is not a revision");
    }

    static void testTriggersActionsAndTokens() {
        List<BlockEditorCore.TriggerItem> people = new ArrayList<>();
        people.add(new BlockEditorCore.TriggerItem("u1", "Alice Chen", "Design", "lead", "#3B82F6", "ui ux", "[@Alice](user:u1)", "@Alice", "ev_mention"));
        people.add(new BlockEditorCore.TriggerItem("u2", "Bob Lee", "Infra", "", "", "", "[@Bob](user:u2)", "@Bob", ""));
        List<BlockEditorCore.TriggerItem> pages = new ArrayList<>();
        pages.add(new BlockEditorCore.TriggerItem("p1", "Launch Plan", "Q4", "", "#10B981", "", "[[page:p1]]", "Launch Plan", ""));

        List<BlockEditorCore.Trigger> triggers = new ArrayList<>();
        triggers.add(new BlockEditorCore.Trigger("@", "People", "popover", "", people));
        triggers.add(new BlockEditorCore.Trigger("[[", "Pages", "sheet", "", pages));
        triggers.add(new BlockEditorCore.Trigger(":", "Cmd", "action", "ev_cmd", null));

        List<BlockEditorCore.ToolbarAction> actions = new ArrayList<>();
        actions.add(new BlockEditorCore.ToolbarAction("tb1", "Mention", "at", "@", "", ""));
        actions.add(new BlockEditorCore.ToolbarAction("tb2", "Cite", "quote", "", "> Line 1\n> — Ref", ""));

        BlockEditorCore.DocumentData rich = new BlockEditorCore.DocumentData(
            "doc-rich", "Spec", "", "", "# Hi", false, "", "blk-1234", "", true, new BlockEditorCore.Draft("Draft", "Kept"), null, triggers, actions
        );
        check(rich.triggers.size() == 3, "3 triggers");
        check(rich.toolbarActions.size() == 2, "2 toolbar actions");

        // Trigger detection.
        BlockEditorCore.TriggerMatch m1 = BlockEditorCore.detectTrigger(triggers, "Hi @ali", 7, null);
        check(m1 != null && "@".equals(m1.prefix) && "ali".equals(m1.query) && m1.start == 3 && m1.end == 7, "@ detect");
        BlockEditorCore.TriggerMatch m2 = BlockEditorCore.detectTrigger(triggers, "See [[Launch Pl", 15, null);
        check(m2 != null && "[[".equals(m2.prefix) && "Launch Pl".equals(m2.query) && m2.start == 4 && m2.end == 15, "[[ detect with space");
        check(BlockEditorCore.detectTrigger(triggers, "See [[Launch]] ok", 17, null) == null, "closed [[ ignored");
        check(BlockEditorCore.detectTrigger(triggers, "user@host", 9, null) == null, "mid-word @ ignored");

        // Token range exclusion.
        List<int[]> bounds = new ArrayList<>();
        bounds.add(new int[]{3, 9});
        check(BlockEditorCore.detectTrigger(triggers, "Hi @Alice", 9, bounds) == null, "token overlap ignored");

        // Filter ordering & keyword match.
        List<BlockEditorCore.TriggerItem> byKw = BlockEditorCore.filterTriggerItems(triggers.get(0), "ux");
        check(byKw.size() == 1 && "u1".equals(byKw.get(0).id), "keyword filter");

        // Token serialization (including multi-line blockquote citation wire text).
        List<int[]> serBounds = new ArrayList<>();
        serBounds.add(new int[]{3, 9});
        serBounds.add(new int[]{14, 25});
        List<String> wires = new ArrayList<>();
        wires.add("[@Alice](user:u1)");
        wires.add("[[page:p1]]");
        String serialized = BlockEditorCore.serializeTokenizedText("Hi @Alice see Launch Plan!", serBounds, wires);
        check("Hi [@Alice](user:u1) see [[page:p1]]!".equals(serialized), "serialized tokens: " + serialized);

        // Hex color helper.
        check(BlockEditorCore.isValidHexColorRGB("#3B82F6"), "valid hex");
        check(!BlockEditorCore.isValidHexColorRGB("#FFF"), "short hex rejected");
        check(BlockEditorCore.parseHexColorRGB("#3B82F6", 0) == 0xFF3B82F6, "parsed hex");

        // Validation rejections.
        boolean rejectedActionNoEv = false;
        try {
            List<BlockEditorCore.Trigger> bad = new ArrayList<>();
            bad.add(new BlockEditorCore.Trigger(":", "Cmd", "action", "", null));
            new BlockEditorCore.DocumentData("doc-1", "", "", "", "", false, "", "", "", false, null, null, bad, null);
        } catch (IllegalArgumentException expected) {
            rejectedActionNoEv = true;
        }
        check(rejectedActionNoEv, "action trigger without event rejected");

        boolean rejectedUndeclaredPrefix = false;
        try {
            List<BlockEditorCore.ToolbarAction> badAct = new ArrayList<>();
            badAct.add(new BlockEditorCore.ToolbarAction("tb1", "Go", "at", "@", "", ""));
            new BlockEditorCore.DocumentData("doc-1", "", "", "", "", false, "", "", "", false, null, null, null, badAct);
        } catch (IllegalArgumentException expected) {
            rejectedUndeclaredPrefix = true;
        }
        check(rejectedUndeclaredPrefix, "undeclared triggerPrefix rejected");
    }
}
`
	mustErr(t, os.WriteFile(testFile, []byte(source), 0o600))
	classes := filepath.Join(tmp, "classes")
	mustErr(t, os.MkdirAll(classes, 0o755))
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-Xlint:-options", "-Werror",
		"-d", classes, "BlockEditorCore.java", testFile).CombinedOutput(); err != nil {
		t.Fatalf("compile BlockEditorCore JVM tests: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", classes, "dev.gofastr.blockeditor.BlockEditorCoreTest").CombinedOutput(); err != nil {
		t.Fatalf("run BlockEditorCoreTest: %v\n%s", err, output)
	}
}

func androidJar() string {
	var roots []string
	for _, name := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(name); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	for _, root := range roots {
		jars, _ := filepath.Glob(filepath.Join(root, "platforms", "android-*", "android.jar"))
		if len(jars) > 0 {
			return jars[len(jars)-1]
		}
	}
	return ""
}

func TestIOSAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("slow: typechecks the UIKit renderer")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires macOS and Xcode")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "BlockEditorCatalog.swift")
	catalogSrc := `func installBlockEditor() {
    GofastrBlockEditorComponent.bridge = IOSBlockEditorBridge(
        save: { _, _, _, _ in "{\"ok\":true}" },
        leave: { _, _, _, _ in "{\"ok\":true}" },
        cancel: { _ in }
    )
    MobileComponentExtensions.install([GofastrBlockEditorComponent.self])
}
`
	mustErr(t, os.WriteFile(catalog, []byte(catalogSrc), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "prepare UIKit simulator renderer")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, catalog, "GofastrBlockEditor.swift"); err != nil {
		t.Fatalf("compile UIKit adapter with renderer: %v", err)
	}
}

func TestIOSFoundationMarkdownAndDecode(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("slow: compiles Foundation Swift fixture")
	}
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("swiftc unavailable")
	}
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "main.swift")
	harness := `import Foundation

func expect(_ cond: Bool, _ msg: String) {
    if !cond {
        fputs("FAIL: \(msg)\n", stderr)
        exit(1)
    }
}

// 1. Document decode & Markdown round-trip.
let payload = """
{"id":"doc-1","title":"Notes","subtitle":"Draft","badge":"V1","markdown":"# Heading\\n\\n- [x] Ship\\n- [ ] Polish\\n\\n> [!NOTE]\\n> Remember tests\\n\\n` + "```" + `swift\\nprint(1)\\n` + "```" + `\\n\\n---","saveSession":"blk-0123456789abcdef"}
"""
let doc = try GofastrBlockEditorDocument.decode(payload)
expect(doc.id == "doc-1", "doc id")
expect(doc.saveSession == "blk-0123456789abcdef", "saveSession")
expect(doc.canSave == true, "canSave")

let noSessionDoc = try GofastrBlockEditorDocument.decode("{\"id\":\"doc-nosave\"}")
expect(noSessionDoc.canSave == false, "canSave false without saveSession")
let readOnlyDoc = try GofastrBlockEditorDocument.decode("{\"id\":\"doc-ro\",\"readOnly\":true,\"saveSession\":\"blk-1234\"}")
expect(readOnlyDoc.canSave == false, "canSave false when readOnly")

let parsed = GofastrBlockMarkdown.parse(doc.markdown ?? "")
expect(parsed.count == 6, "parsed count \(parsed.count)")
expect(parsed[0].kind == .heading1 && parsed[0].text == "Heading", "heading1")
expect(parsed[1].kind == .todo && parsed[1].checked && parsed[1].text == "Ship", "todo checked")
expect(parsed[2].kind == .todo && !parsed[2].checked && parsed[2].text == "Polish", "todo unchecked")
expect(parsed[3].kind == .callout && parsed[3].text == "Remember tests", "callout")
expect(parsed[4].kind == .code && parsed[4].language == "swift" && parsed[4].text == "print(1)", "code")
expect(parsed[5].kind == .divider, "divider")
let rendered = GofastrBlockMarkdown.render(parsed)
let reparsed = GofastrBlockMarkdown.parse(rendered)
expect(reparsed.map(\.kind) == parsed.map(\.kind), "round-trip kinds")
expect(reparsed.map(\.text) == parsed.map(\.text), "round-trip texts")
expect(reparsed.map(\.checked) == parsed.map(\.checked), "round-trip checked")
expect(reparsed.map(\.language) == parsed.map(\.language), "round-trip language")

// Empty headings/lists, nested code fences, and ASCII-only numbered prefix.
let edgeInput: [GofastrEditorBlock] = [
    GofastrEditorBlock(kind: .heading1, text: ""),
    GofastrEditorBlock(kind: .heading2, text: ""),
    GofastrEditorBlock(kind: .heading3, text: ""),
    GofastrEditorBlock(kind: .bullet, text: ""),
    GofastrEditorBlock(kind: .numbered, text: ""),
    GofastrEditorBlock(kind: .code, text: "line\n` + "```" + `go\nx\n` + "```" + `", language: "md")
]
let edgeRendered = GofastrBlockMarkdown.render(edgeInput)
let edgeReparsed = GofastrBlockMarkdown.parse(edgeRendered)
expect(edgeReparsed.map(\.kind) == edgeInput.map(\.kind), "edge kinds")
expect(edgeReparsed.map(\.text) == edgeInput.map(\.text), "edge texts")
expect(edgeReparsed.map(\.language) == edgeInput.map(\.language), "edge language")
let arabicNumber = GofastrBlockMarkdown.parse("١. not numbered")
expect(arabicNumber.count == 1 && arabicNumber[0].kind == .paragraph, "non-ASCII digits stay paragraph")

// 2. Payload validation rejections.
let invalidPayloads = [
    "{\"id\":\"\"}",
    "{\"id\":\"../bad\"}",
    "{\"id\":\".\"}",
    "{\"id\":\"..\"}",
    "{\"id\":\"d1\",\"saveSession\":\"https://example.com/save\"}",
    "{\"id\":\"d1\",\"saveSession\":\"blk-\"}",
    "{\"id\":\"d1\",\"saveSession\":\"blk-../bad\"}",
    "{\"id\":\"d1\",\"revision\":\"bad revision\"}",
    "{\"id\":\"d1\",\"saveSession\":\"not-blk\"}"
]
for bad in invalidPayloads {
    var threw = false
    do { _ = try GofastrBlockEditorDocument.decode(bad) } catch { threw = true }
    expect(threw, "expected decode failure for \(bad)")
}
let tooManyMD = String(repeating: "- x\\n", count: 2001)
var threwBlocks = false
do { _ = try GofastrBlockEditorDocument.decode("{\"id\":\"d1\",\"markdown\":\"\(tooManyMD)\"}") } catch { threwBlocks = true }
expect(threwBlocks, "expected MaxBlocks decode failure")

// 3. SaveCoordinator with mock IOSBlockEditorBridge.
var workQueue: [() -> Void] = []
var mainQueue: [() -> Void] = []
let coordinator = GofastrBlockEditorSaveCoordinator(
    dispatchWork: { workQueue.append($0) },
    dispatchMain: { mainQueue.append($0) }
)

var saveCalls: [(String, String, String)] = []
var saveRevisions: [String] = []
var cancelCalls: [String] = []
var leaveCalls: [[String]] = []
var nextSaveResponse = "{\"ok\":true}"
let bridge = IOSBlockEditorBridge(
    save: { s, r, t, m in
        saveRevisions.append(r)
        saveCalls.append((s, t, m))
        return nextSaveResponse
    },
    leave: { s, r, t, m in
        leaveCalls.append([s, r, t, m])
        return "{\"ok\":true}"
    },
    cancel: { s in
        cancelCalls.append(s)
    }
)

// Guarded when readOnly, empty session, invalid session, or nil bridge.
expect(!coordinator.startSave(readOnly: true, session: "blk-1", revision: "", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "readOnly blocked")
expect(!coordinator.startSave(readOnly: false, session: "", revision: "", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "empty session blocked")
expect(!coordinator.startSave(readOnly: false, session: "bad", revision: "", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "invalid session blocked")
expect(!coordinator.startSave(readOnly: false, session: "blk-1", revision: "", title: "T", markdown: "M", bridge: nil, onStart: {}, onComplete: { _, _, _, _ in }), "nil bridge blocked")
expect(saveCalls.isEmpty, "zero calls on guarded attempts")

// Save success + duplicate-save guard.
var startedCount = 0
var completions: [(Bool, String, String)] = []
let started1 = coordinator.startSave(
    readOnly: false,
    session: "blk-ok1",
    revision: "r1",
    title: "Title 1",
    markdown: "# Body 1",
    bridge: bridge,
    onStart: { startedCount += 1 },
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(started1 && coordinator.isSaving && startedCount == 1, "save 1 started")
let dup = coordinator.startSave(
    readOnly: false,
    session: "blk-ok1",
    revision: "r1",
    title: "Title 1",
    markdown: "# Body 1",
    bridge: bridge,
    onStart: { startedCount += 1 },
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(!dup && startedCount == 1 && workQueue.count == 1, "duplicate save blocked")
workQueue.removeFirst()()
expect(saveCalls.count == 1 && saveCalls[0].0 == "blk-ok1" && saveCalls[0].1 == "Title 1" && saveCalls[0].2 == "# Body 1", "bridge save args")
mainQueue.removeFirst()()
expect(!coordinator.isSaving && completions.count == 1 && completions[0].0 == true, "save 1 succeeded")
expect(saveRevisions == ["r1"], "save carries the revision")
expect(GofastrBlockEditorSaveCoordinator.parseResponse("{\"ok\":true,\"revision\":\"r7\"}") == (true, "r7"), "revision parsed")

// Save error response.
nextSaveResponse = "{\"ok\":false,\"error\":\"disk full\"}"
let started2 = coordinator.startSave(
    readOnly: false,
    session: "blk-err1",
    revision: "r1",
    title: "Title 2",
    markdown: "M2",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(started2, "save 2 started")
workQueue.removeFirst()()
mainQueue.removeFirst()()
expect(!coordinator.isSaving && completions.count == 2 && completions[1].0 == false, "save 2 failed cleanly")

// Cancel in-flight save + generation fence drops stale completion.
nextSaveResponse = "{\"ok\":true}"
let started3 = coordinator.startSave(
    readOnly: false,
    session: "blk-cancel1",
    revision: "r1",
    title: "Title 3",
    markdown: "M3",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(started3 && coordinator.isSaving, "save 3 started")
workQueue.removeFirst()()
coordinator.cancelInFlightSave(bridge: bridge)
expect(!coordinator.isSaving, "cancel clears isSaving")
expect(cancelCalls == ["blk-cancel1"], "cancel calls bridge.cancel")
// Stale main-queue completion must be ignored!
mainQueue.removeFirst()()
expect(completions.count == 2, "stale completion ignored by generation fence")

// Dispose cancels active save and blocks future saves.
let started4 = coordinator.startSave(
    readOnly: false,
    session: "blk-dispose1",
    revision: "r1",
    title: "Title 4",
    markdown: "M4",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(started4, "save 4 started")
coordinator.dispose(bridge: bridge)
expect(cancelCalls == ["blk-cancel1", "blk-dispose1"], "dispose notifies bridge.cancel")
expect(!coordinator.startSave(readOnly: false, session: "blk-after", revision: "", title: "Title 5", markdown: "M5", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "disposed blocks save")

// A closing editor hands over its text once, after a save in flight.
workQueue = []
mainQueue = []
func closing() -> GofastrBlockEditorSaveCoordinator {
    leaveCalls = []
    return GofastrBlockEditorSaveCoordinator(dispatchWork: { workQueue.append($0) }, dispatchMain: { mainQueue.append($0) })
}
let idle = closing()
idle.leave(session: "blk-l1", revision: "r1", title: "T", markdown: "Unsaved", bridge: bridge)
idle.dispose(bridge: bridge)
workQueue.removeFirst()()
expect(leaveCalls == [["blk-l1", "r1", "T", "Unsaved"]], "unsaved text is saved on leaving")
for (response, text, want) in [
    ("{\"ok\":true,\"revision\":\"r2\"}", "Sent", []),
    ("{\"ok\":true,\"revision\":\"r2\"}", "Sent and more", [["blk-l2", "r2", "T", "Sent and more"]]),
    ("{\"ok\":false}", "Sent", [["blk-l2", "r1", "T", "Sent"]]),
] as [(String, String, [[String]])] {
    let busy = closing()
    nextSaveResponse = response
    _ = busy.startSave(readOnly: false, session: "blk-l2", revision: "r1", title: "T", markdown: "Sent", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in })
    busy.leave(session: "blk-l2", revision: "r1", title: "T", markdown: text, bridge: bridge)
    busy.dispose(bridge: bridge)
    expect(workQueue.count == 1 && leaveCalls.isEmpty, "leaving waits for the save in flight")
    workQueue.removeFirst()()
    expect(leaveCalls == want, "leaving after \(response) saves what is missing, got \(leaveCalls)")
}
expect(cancelCalls.count == 2, "leaving cancels nothing")

// Closing after Go stored a save, before the editor heard of it.
nextSaveResponse = "{\"ok\":true,\"revision\":\"r2\"}"
for (text, want) in [("Sent", []), ("Sent and more", [["blk-l4", "r2", "T", "Sent and more"]])] as [(String, [[String]])] {
    let stored = closing()
    _ = stored.startSave(readOnly: false, session: "blk-l4", revision: "r1", title: "T", markdown: "Sent", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in })
    workQueue.removeFirst()()
    stored.leave(session: "blk-l4", revision: "r1", title: "T", markdown: text, bridge: bridge)
    workQueue.removeFirst()()
    expect(leaveCalls == want, "a stored save is known to the last one, got \(leaveCalls)")
}

// Two documents leave during the first one's slow save.
let both = closing()
_ = both.startSave(readOnly: false, session: "blk-a", revision: "a1", title: "A", markdown: "Sent", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in })
both.leave(session: "blk-a", revision: "a1", title: "A", markdown: "Last", bridge: bridge)
let slow = workQueue.removeFirst()
expect(both.startSave(readOnly: false, session: "blk-b", revision: "b1", title: "B", markdown: "Sent", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "the second document saves")
workQueue.removeFirst()()
both.leave(session: "blk-b", revision: "b1", title: "B", markdown: "Last", bridge: bridge)
workQueue.removeFirst()()
slow()
expect(leaveCalls == [["blk-b", "r2", "B", "Last"], ["blk-a", "r2", "A", "Last"]], "each document keeps its own last text, got \(leaveCalls)")

// Saves the editor is not sure about.
func shared(_ revision: String, _ markdown: String) throws -> GofastrBlockEditorDocument {
    try GofastrBlockEditorDocument.decode("{\"id\":\"d\",\"title\":\"T\",\"revision\":\"\(revision)\",\"markdown\":\"\(markdown)\",\"autoSave\":true,\"saveSession\":\"blk-mem\"}")
}
var unsure = GofastrBlockEditorTextBase(title: "T", markdown: "Theirs", revision: "r1")
unsure.restored()
expect(!unsure.offer(title: "T", markdown: "Theirs", revision: "r2", currentTitle: "T", currentMarkdown: "Mine", held: true) && unsure.waiting && unsure.revision == "r1", "a draft keeps the revision it started from")
expect(!unsure.offer(title: "T", markdown: "Theirs", revision: "r2", currentTitle: "T", currentMarkdown: "Theirs", held: false) && unsure.revision == "r2", "until the text is the stored one again")
unsure = GofastrBlockEditorTextBase(title: "T", markdown: "Theirs", revision: "r1")
unsure.restored()
_ = unsure.saved(title: "T", markdown: "Mine", revision: "r2")
expect(!unsure.offer(title: "T", markdown: "Mine", revision: "r3", currentTitle: "T", currentMarkdown: "Mine too", held: true) && unsure.revision == "r3", "or is saved")

unsure = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "r1")
let firstID = unsure.id
unsure.saving(title: "T ", markdown: "One two")
unsure.stopSaving()
unsure.failed()
expect(unsure.id == firstID, "every try names the same start")
expect(!unsure.offer(title: "T", markdown: "One two", revision: "r2", currentTitle: "T", currentMarkdown: "One two three", held: true) && !unsure.waiting && unsure.revision == "r2", "text stored without an answer is recognized")
expect(unsure.id != firstID, "a new revision has a new ID")

unsure = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "r1")
unsure.saving(title: "T", markdown: "Mine")
_ = unsure.saved(title: "T", markdown: "Mine", revision: "r2")
expect(!unsure.offer(title: "T", markdown: "Mine\n\nTheirs", revision: "r2", currentTitle: "T", currentMarkdown: "Mine and more", held: true) && unsure.waiting && unsure.revision == "r1", "text the app changed while storing it is not replaced")
unsure = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "r1")
_ = unsure.saved(title: "T", markdown: "Mine", revision: "r2")
_ = unsure.offer(title: "T", markdown: "Mine", revision: "r2", currentTitle: "T", currentMarkdown: "Mine", held: false)
expect(!unsure.offer(title: "T", markdown: "Mine", revision: "r2", currentTitle: "T", currentMarkdown: "Mine and more", held: true) && !unsure.waiting && unsure.revision == "r2", "confirmed text is saved over")

unsure = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "")
unsure.failed()
expect(!unsure.offer(title: "T", markdown: "Theirs", revision: "", currentTitle: "T", currentMarkdown: "Mine", held: true) && unsure.waiting, "without a revision a new try waits for the person")
_ = unsure.saved(title: "T", markdown: "Mine", revision: "")
expect(!unsure.waiting, "who can still save")

// A failed save may have been stored, so going back to the old text is a change.
unsure = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "r1")
expect(!unsure.isDirty(title: "T ", markdown: "One") && unsure.isDirty(title: "T", markdown: "One two"), "only another text is a change")
unsure.saving(title: "T", markdown: "One two")
unsure.failed()
_ = unsure.stopSaving()
expect(unsure.isDirty(title: "T", markdown: "One"), "but not after a failed save")
_ = unsure.offer(title: "T", markdown: "One", revision: "r1", currentTitle: "T", currentMarkdown: "One", held: true)
expect(unsure.isDirty(title: "T", markdown: "One"), "nor after a refresh from before it")
_ = unsure.offer(title: "T", markdown: "Theirs", revision: "r2", currentTitle: "T", currentMarkdown: "One", held: true)
expect(unsure.waiting && !unsure.isDirty(title: "T", markdown: "One"), "unless newer text waits")
expect(unsure.offer(title: "T", markdown: "Theirs", revision: "r2", currentTitle: "T", currentMarkdown: "One", held: false) && !unsure.isDirty(title: "T", markdown: "Theirs"), "which then shows")
unsure = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "")
unsure.saving(title: "T", markdown: "One two")
unsure.failed()
_ = unsure.stopSaving()
_ = unsure.offer(title: "T", markdown: "One two", revision: "", currentTitle: "T", currentMarkdown: "One two", held: true)
expect(!unsure.isDirty(title: "T", markdown: "One two"), "text the app sends was stored")

// The number of a save grows, also across editors.
let firstSave = unsure.saveID.split(separator: ".")
let secondSave = GofastrBlockEditorTextBase(title: "", markdown: "", revision: "").saveID.split(separator: ".")
expect(String(firstSave[0]) == unsure.id && Int(firstSave[1])! < Int(secondSave[1])!, "saves are numbered")

let memory = GofastrBlockEditorMemory.of(try shared("r1", "One"))
expect(memory === GofastrBlockEditorMemory.of(try shared("r2", "Two")), "a document has one memory")
memory.saved(GofastrBlockEditorSentText(session: "blk-mem.a", revision: "r1", title: "T", markdown: "Two"), as: "r2")
memory.saved(GofastrBlockEditorSentText(session: "blk-mem.b", revision: "r2", title: "T", markdown: "Three"), as: "r3")
for old in ["r1", "r2"] {
    let now = memory.current(try shared(old, "One"), opening: true)
    expect(now.markdown == "Three" && now.revision == "r3", "an old document shows the last save")
}
expect(memory.current(try shared("r4", "Theirs"), opening: true).markdown == "Theirs", "a newer one is shown")

// The answer to an earlier save can arrive after that of a later one.
let late = GofastrBlockEditorMemory()
late.saved(GofastrBlockEditorSentText(session: "blk-mem.b.10", revision: "r2", title: "T", markdown: "Three"), as: "r3")
late.saved(GofastrBlockEditorSentText(session: "blk-mem.a.9", revision: "r1", title: "T", markdown: "Two"), as: "r2")
for old in ["r1", "r2", "r3"] {
    expect(late.current(try shared(old, "One"), opening: true).revision == "r3", "the later save stays the latest, from \(old)")
}
late.saved(GofastrBlockEditorSentText(session: "blk-mem.b.11", revision: "r3", title: "T", markdown: "Four"), as: "r4")
expect(late.current(try shared("r3", "Three"), opening: true).markdown == "Four", "the next save is remembered")
late.saved(GofastrBlockEditorSentText(session: "blk-mem.b.8", revision: "r3", title: "T", markdown: "Early"), as: "r3b")
expect(late.current(try shared("r3b", "Early"), opening: true).markdown == "Four", "saves of one base are stored in order")
late.saved(GofastrBlockEditorSentText(session: "blk-mem.c.7", revision: "r3", title: "T", markdown: "Other"), as: "r5")
expect(late.current(try shared("r5", "Other"), opening: true).markdown == "Other", "those of two may not be")

// The last text of an editor waits for the next one until a handler got it.
var leaveAnswer = "{\"ok\":false,\"error\":\"invalid title\",\"unhandled\":true}"
let answering = IOSBlockEditorBridge(save: { _, _, _, _ in leaveAnswer }, leave: { _, _, _, _ in leaveAnswer }, cancel: { _ in })
let last = closing()
last.memory = memory
last.leave(session: "blk-mem.c.4", revision: "r3", title: "T", markdown: "Last", bridge: answering)
workQueue.removeFirst()()
let left = memory.take()
expect(left?.markdown == "Last" && memory.take() == nil, "the next editor gets it once")
if let left {
    unsure = GofastrBlockEditorTextBase(title: "T", markdown: "Three", revision: "r3")
    unsure.takeOver(left)
    expect(unsure.id == "c" && unsure.revision == "r3" && !unsure.waiting, "and goes on from there")
    expect(unsure.isDirty(title: "T", markdown: "Three"), "its text may have been stored")
    unsure = GofastrBlockEditorTextBase(title: "T", markdown: "Theirs", revision: "r9")
    unsure.takeOver(left)
    expect(unsure.waiting && unsure.revision == "r3", "also beside newer text")
}
for handled in ["{\"ok\":false,\"error\":\"changed\"}", "{\"ok\":true,\"revision\":\"r5\"}"] {
    leaveAnswer = handled
    last.leave(session: "blk-mem.c", revision: "r3", title: "T", markdown: "Last", bridge: answering)
    workQueue.removeFirst()()
    expect(memory.take() == nil, "text a handler got is not kept: \(handled)")
}
expect(memory.current(try shared("r3", "Three"), opening: true).markdown == "Last", "a last save is remembered")

var auto = GofastrBlockEditorAutoSave()
expect(auto.changed(title: "T", markdown: "One", newerWaiting: false), "changed text starts a timer")
expect(!auto.changed(title: "T", markdown: "One", newerWaiting: false), "one timer for one text")
auto.finished(false)
expect(!auto.changed(title: "T", markdown: "Two", newerWaiting: true), "refused text waits for the newer version")
expect(!auto.changed(title: "T", markdown: "One", newerWaiting: false), "failed text waits for a change")
auto.retry()
expect(auto.changed(title: "T", markdown: "One", newerWaiting: false), "or for a refresh")
expect(auto.mayTry(newerWaiting: false) && !auto.mayTry(newerWaiting: true), "refused text is not tried again by itself")
auto.finished(true)
var waits: [Double] = []
for i in 0..<6 {
    auto.finished(false)
    expect(auto.firstFailure == (i == 0), "only the first failure is announced")
    waits.append(auto.retryDelay)
}
expect(waits == [5, 10, 20, 40, 60, 60], "the waits get longer, got \(waits)")
auto.pressed()
auto.finished(false)
expect(auto.retryDelay == 5 && auto.firstFailure, "pressing Save starts over")

let drafted = try GofastrBlockEditorDocument.decode("{\"id\":\"d1\",\"autoSave\":true,\"saveSession\":\"blk-1234\",\"draft\":{\"title\":\"T\",\"markdown\":\"Kept\"}}")
expect(drafted.savesItself && drafted.draft?.markdown == "Kept", "autoSave and draft decoded")

let known = [
    GofastrBlockEditorToken(label: "@Al", text: "[@Al](/p/1)", tint: nil),
    GofastrBlockEditorToken(label: "ENG-1", text: "[ENG-1](/t/1)", tint: "#FF0000"),
]
let linked = "Hi [@Al](/p/1), see [ENG-1](/t/1)[@Al](/p/1)!"
let cut = GofastrBlockEditorToken.split(linked, known: known)
expect(cut.map { $0.token?.label ?? $0.text } == ["Hi ", "@Al", ", see ", "ENG-1", "@Al", "!"], "labels are shown, got \(cut)")
expect(cut.map(\.text).joined() == linked, "links are saved unchanged")
expect(GofastrBlockEditorToken.split("[@Al](/p/2)", known: known).count == 1, "other links stay as they are")
let many = (0..<500).map { GofastrBlockEditorToken(label: "a\($0)", text: "[a](/\($0))", tint: nil) }
let began = Date()
let crowded = GofastrBlockEditorToken.split(String(repeating: "[a](/0) ", count: 5000) + many.map(\.text).joined(separator: " "), known: many)
expect(crowded.filter { $0.token != nil }.count == 5500, "every link is shown")
expect(Date().timeIntervalSince(began) < 10, "a long text with many links is not searched over and over, took \(Date().timeIntervalSince(began))")
expect([3, 5, 14, linked.utf16.count].map { GofastrBlockEditorToken.offset($0, in: cut) { $0.label.count } } == [3, 6, 6, 21], "offsets around a link")

var base = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "r1")
expect(base.offer(title: "T", markdown: "Two", revision: "r2", currentTitle: "T", currentMarkdown: "One", held: false) && base.revision == "r2", "clean editor shows newer text")
expect(!base.offer(title: "T", markdown: "Three", revision: "r3", currentTitle: "T", currentMarkdown: "Mine", held: true) && base.waiting && base.revision == "r2", "unsaved text keeps its revision")
expect(!base.offer(title: "T", markdown: "Two", revision: "r4", currentTitle: "T", currentMarkdown: "Mine", held: true) && !base.waiting && base.revision == "r4", "same text moves the revision")
_ = base.saved(title: "T", markdown: "Mine", revision: "r5")
expect(base.revision == "r5" && base.markdown == "Mine", "a save moves the revision")
_ = base.saved(title: "T", markdown: "Mine 2", revision: "")
expect(base.revision == "r5", "a save without a revision keeps it")
expect(!base.offer(title: "T", markdown: "Landed", revision: "r6", currentTitle: "T", currentMarkdown: "Landed", held: true) && base.revision == "r6", "a save that landed is recognized")
expect(!base.offer(title: "T", markdown: "Other", revision: "", currentTitle: "T", currentMarkdown: "Mine", held: true) && !base.waiting, "no revisions, no notice")
_ = base.offer(title: "T", markdown: "Older", revision: "r7", currentTitle: "T", currentMarkdown: "Mine", held: true)
base.saving()
_ = base.offer(title: "T", markdown: "Older", revision: "r7", currentTitle: "T", currentMarkdown: "Mine", held: true)
expect(!base.saved(title: "T", markdown: "Mine", revision: "r8") && !base.waiting, "a save replaces the text it was warned about")
base.saving()
_ = base.offer(title: "T", markdown: "Newest", revision: "r9", currentTitle: "T", currentMarkdown: "Mine", held: true)
expect(base.saved(title: "T", markdown: "Mine", revision: "r8"), "text that arrived during a save is offered again")
expect(base.offer(title: "T", markdown: "Newest", revision: "r9", currentTitle: "T", currentMarkdown: "Mine", held: false) && base.revision == "r9", "waiting text shows once nothing holds it")
base.saving()
_ = base.offer(title: "T", markdown: "Sent", revision: "r10", currentTitle: "T", currentMarkdown: "Sent and more", held: true)
expect(!base.saved(title: "T", markdown: "Sent", revision: "r10") && !base.waiting, "a save's own text is not newer")
base.saving()
_ = base.offer(title: "T", markdown: "Sent", revision: "r12", currentTitle: "T", currentMarkdown: "Mine", held: true)
expect(base.revision == "r10" && base.saved(title: "T", markdown: "Mine", revision: "r11"), "a save undone elsewhere is offered again")
expect(base.offer(title: "T", markdown: "Sent", revision: "r12", currentTitle: "T", currentMarkdown: "Mine", held: false) && base.revision == "r12", "a save undone elsewhere is shown")
base.saving()
_ = base.offer(title: "T", markdown: "Mine", revision: "r14", currentTitle: "T", currentMarkdown: "Mine", held: true)
expect(base.saved(title: "T", markdown: "Mine", revision: "r13") && !base.offer(title: "T", markdown: "Mine", revision: "r14", currentTitle: "T", currentMarkdown: "Mine", held: false) && base.revision == "r14", "a late answer keeps the newer revision")
base.saving()
expect(!base.stopSaving(), "a failed save with no refresh offers nothing")
base.saving()
_ = base.offer(title: "T", markdown: "Else", revision: "r15", currentTitle: "T", currentMarkdown: "Mine", held: true)
expect(base.stopSaving() && !base.stopSaving(), "a refresh during a failed save is offered again once")
let oldBlocks = GofastrBlockMarkdown.parse("One\n\nTwo")
let newBlocks = GofastrBlockMarkdown.parse("Zero\n\nOne\n\nTwo")
var typing = oldBlocks
typing[1].text = "Two "
let spaced = GofastrBlockEditorTextBase.keep(typing, in: newBlocks, typing: 1)
expect(spaced.count == 3 && spaced[2] == typing[1], "a space after the last word stays")
expect(GofastrBlockEditorTextBase.keep(typing, in: GofastrBlockMarkdown.parse("One\n\nOh Two"), typing: 1)[1].text == "Oh Two ", "also when its paragraph changed")
typing[1].text = "Two\n"
expect(GofastrBlockEditorTextBase.keep(typing, in: newBlocks, typing: 1).last?.text == "Two\n", "a line break after the last word stays too")
for (text, typed) in [("One\n\nTwo", " One"), ("# Big\n\nEnd", "Big "), ("- [ ] Milk\n- [ ] Eggs", "Milk "), ("> A\n> B\n\nEnd", "A \nB"), ("Mid\n\nEnd", "Mid\n")] {
    var mid = GofastrBlockMarkdown.parse(text)
    mid[0].text = typed
    expect(GofastrBlockMarkdown.render(mid) == text, "outer spaces are not stored: \(typed)")
    expect(GofastrBlockEditorTextBase.keep(mid, in: GofastrBlockMarkdown.parse("Zero\n\n" + text), typing: 0)[1] == mid[0], "the block being typed in keeps them: \(typed)")
}
var lineBreak = GofastrBlockMarkdown.parse("One")
lineBreak[0].text = "One\n"
expect(GofastrBlockMarkdown.render(GofastrBlockEditorTextBase.keep(lineBreak, in: GofastrBlockMarkdown.parse("> One"), typing: 0)) == "> One", "a refresh alone changes nothing stored")
lineBreak = GofastrBlockMarkdown.parse("One\n\nTwo")
lineBreak.insert(GofastrEditorBlock(kind: .paragraph), at: 1)
expect(GofastrBlockMarkdown.render(GofastrBlockEditorTextBase.keep(lineBreak, in: GofastrBlockMarkdown.parse("1. One\n2. Two"), typing: 1)) == "1. One\n2. Two", "nor the numbers of a list")
let quote = GofastrEditorBlock(kind: .quote, text: "One \nTwo")
expect(GofastrBlockEditorTextBase.withTypedSpaces("One\nTwo more", from: quote) == "One \nTwo more", "a space inside a quote stays when another line changed")
expect(GofastrBlockEditorTextBase.withTypedSpaces("Zero\nOne\nTwo", from: quote) == "Zero\nOne \nTwo", "also when its line moved")
let manyLines = (0..<20000).map { "Line \($0)" }
let spacedLines = manyLines.joined(separator: " \n")
let quoteStarted = Date()
expect(GofastrBlockEditorTextBase.withTypedSpaces(manyLines.joined(separator: "\n") + "\nmore", from: GofastrEditorBlock(kind: .quote, text: spacedLines)) == spacedLines + "\nmore", "every line of a long quote keeps its space")
expect(Date().timeIntervalSince(quoteStarted) < 10, "a long quote is not searched once for every line")
expect(GofastrBlockEditorTextBase.withOuterSpaces("One more", around: " One\n") == " One more\n", "also around newer words")
expect(GofastrBlockEditorTextBase.withOuterSpaces("New", around: "  ") == "New", "but not from an empty text")
typing[1].text = "Two "
expect(GofastrBlockEditorTextBase.keep(typing, in: GofastrBlockMarkdown.parse("One"), typing: 1) .map { $0.text } == ["One", ""], "a deleted paragraph leaves an empty one to type in")
let unlike = GofastrBlockEditorTextBase.keep(
    GofastrBlockMarkdown.parse("Team plan", ensureNonEmpty: true), in: GofastrBlockMarkdown.parse("Tour of duty", ensureNonEmpty: true), typing: 0)
expect(unlike.count == 2 && unlike[0].text.isEmpty, "one letter in common does not make it the same paragraph")
for (next, want, text) in [("New\n\nQQAB", 1, "QQAB "), ("ABQQ\n\nNew", 0, "ABQQ "), ("New\n\na AB c", 1, "a AB c "), ("some AB more", 0, ""), ("someABmore", 0, ""), ("New", 0, ""), ("1. New\n2. Newer", 0, "")] {
    var mine = GofastrBlockMarkdown.parse("AB")
    mine[0].text = "AB "
    let got = GofastrBlockEditorTextBase.keep(mine, in: GofastrBlockMarkdown.parse(next), typing: 0)
    let at = GofastrBlockEditorTextBase.follow(0, from: mine, to: got)
    expect(at == want && got[want].text == text, "typing goes on in the same paragraph of \(next), got \(String(describing: at))")
    expect(GofastrBlockMarkdown.render(got) == next, "which changes nothing stored in \(next)")
}
for (before, next, after) in [` + cursorMoveLiterals("(", ")") + `] {
    let old = before.replacingOccurrences(of: "|", with: "")
    let mine = [GofastrEditorBlock(kind: .paragraph, text: old)]
    let got = GofastrBlockEditorTextBase.keep(mine, in: GofastrBlockMarkdown.parse(next), typing: 0)
    let text = got[GofastrBlockEditorTextBase.follow(0, from: mine, to: got) ?? 0].text
    let cursor = before.utf16.distance(from: before.startIndex, to: before.firstIndex(of: "|")!)
    let at = String.Index(utf16Offset: GofastrBlockEditorTextBase.follow(cursor, from: old, to: text), in: text)
    let shown = text[..<at] + "|" + text[at...]
    expect(shown == after, "the cursor of \(before) in \(next) is at \(shown)")
}
let numberedBlocks = GofastrBlockMarkdown.parse("1. One\n2. AB\n3. Three")
let unsplit = GofastrBlockEditorTextBase.keep(numberedBlocks, in: GofastrBlockMarkdown.parse("1. One\n2. Three"), typing: 1)
expect(unsplit.count == 3 && GofastrBlockEditorTextBase.follow(1, from: numberedBlocks, to: unsplit) == 2, "an empty paragraph does not split a list")
let empty = GofastrEditorBlock(kind: .paragraph)
var broken = GofastrBlockMarkdown.parse("One\n\nTwo\n\nThree")
broken.insert(empty, at: 2)
for (next, want) in [("Zero\n\nOne\n\nTwo\n\nThree", 3), ("One\n\nTwo more\n\nThree", 2), ("One\n\nThree", 1), ("Two", 1), ("Three", 0), ("", 0)] {
    let at = GofastrBlockEditorTextBase.keep(broken, in: GofastrBlockMarkdown.parse(next), typing: 2).firstIndex { $0.id == empty.id }
    expect(at == want, "a new empty paragraph stays in \(next), got \(String(describing: at))")
}
expect(GofastrBlockEditorTextBase.keep([empty], in: GofastrBlockMarkdown.parse("One"), typing: 0).map { $0.text } == ["One"], "an empty document takes the text")
let keptBlocks = GofastrBlockEditorTextBase.keep(oldBlocks, in: newBlocks)
expect(keptBlocks.count == 3 && keptBlocks[1].id == oldBlocks[0].id && keptBlocks[2].id == oldBlocks[1].id, "unchanged blocks are kept")
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: keptBlocks) == 2, "follows its block")
for (old, next) in [("- [ ] Milk", "- [x] Milk"), ("- Milk", "- [ ] Milk"), ("# Milk", "## Milk"), ("\u{60}\u{60}\u{60}go\nx\n\u{60}\u{60}\u{60}", "\u{60}\u{60}\u{60}js\nx\n\u{60}\u{60}\u{60}")] {
    let taken = GofastrBlockMarkdown.render(GofastrBlockEditorTextBase.keep(GofastrBlockMarkdown.parse(old), in: GofastrBlockMarkdown.parse(next), typing: 0))
    expect(taken == next, "takes \(next), got \(taken)")
}
let editedBlocks = GofastrBlockEditorTextBase.keep(oldBlocks, in: GofastrBlockMarkdown.parse("Zero\n\nOne\n\nTwo more\n\nEnd"))
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: editedBlocks) == 2, "a changed block is found by the one above it")
let dividedBlocks = GofastrBlockEditorTextBase.keep(oldBlocks, in: GofastrBlockMarkdown.parse("One\n\n---\n\nThree"))
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: dividedBlocks) != 1, "a divider takes no text")
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: GofastrBlockMarkdown.parse("Gone")) == 0, "stays in range")
for (offset, old, next, want) in [(3, "One", "One two", 3), (3, "One", "Zero One", 8), (5, "One two", "One, two", 6), (2, "One", "", 0), (4, "One two three", "One 2 three", 4), (6, "One two three", "One 2 three", 5), (2, "aa", "aaa", 2), (2, "👍👎", "👎", 0), (1, "ab", "👍", 0)] {
    let got = GofastrBlockEditorTextBase.follow(offset, from: old, to: next)
    expect(got == want, "\(offset) in \(old) is \(want) in \(next), got \(got)")
}

// 4. Triggers, ToolbarActions decoding & validation.
let richPayload = """
{
  "id": "doc-rich",
  "title": "Spec",
  "triggers": [
    {
      "prefix": "@",
      "label": "People",
      "presentation": "popover",
      "items": [
        {"id": "u1", "label": "Alice Chen", "subtitle": "Design", "badge": "lead", "tint": "#3B82F6", "keywords": "ui ux", "insertText": "[@Alice](user:u1)", "tokenLabel": "@Alice", "event": "ev_mention"},
        {"id": "u2", "label": "Bob Lee", "subtitle": "Infra", "insertText": "[@Bob](user:u2)", "tokenLabel": "@Bob"}
      ]
    },
    {
      "prefix": "[[",
      "label": "Pages",
      "presentation": "sheet",
      "items": [
        {"id": "p1", "label": "Launch Plan", "insertText": "[[page:p1]]", "tokenLabel": "Launch Plan", "tint": "#10B981"}
      ]
    },
    {
      "prefix": ":",
      "label": "Command",
      "presentation": "action",
      "event": "ev_cmd"
    }
  ],
  "toolbarActions": [
    {"id": "tb1", "label": "Mention", "icon": "at", "triggerPrefix": "@"},
    {"id": "tb2", "label": "Cite", "icon": "quote", "insertText": "> Line 1\\n> — Source"},
    {"id": "tb3", "label": "Publish", "icon": "doc", "event": "ev_pub"}
  ]
}
"""
let richDoc = try GofastrBlockEditorDocument.decode(richPayload)
expect(richDoc.triggers?.count == 3, "decoded 3 triggers")
expect(richDoc.toolbarActions?.count == 3, "decoded 3 toolbarActions")
expect(richDoc.triggers?[0].resolvedPresentation == "popover", "popover presentation")
expect(richDoc.triggers?[2].resolvedPresentation == "action", "action presentation")

let badRichPayloads = [
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@ \",\"items\":[]}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@\"},{\"prefix\":\"@\"}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\":\",\"presentation\":\"action\"}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@\",\"presentation\":\"popup\"}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@\",\"items\":[{\"id\":\"u1\",\"label\":\"A\",\"tint\":\"#FFF\"}]}]}",
    "{\"id\":\"d1\",\"toolbarActions\":[{\"id\":\"a1\",\"label\":\"Go\",\"triggerPrefix\":\"@\"}]}",
    "{\"id\":\"d1\",\"toolbarActions\":[{\"id\":\"a1\",\"label\":\"A\"},{\"id\":\"a1\",\"label\":\"B\"}]}"
]
for bad in badRichPayloads {
    var threw = false
    do { _ = try GofastrBlockEditorDocument.decode(bad) } catch { threw = true }
    expect(threw, "expected decode reject for \(bad)")
}

// 5. GofastrBlockTriggerEngine detect & filter.
let trigs = richDoc.triggers ?? []
let mAt = GofastrBlockTriggerEngine.detect(in: "Hello @ali" as NSString, cursorLocation: 10, triggers: trigs)
expect(mAt?.trigger.prefix == "@" && mAt?.query == "ali" && mAt?.replaceRange == NSRange(location: 6, length: 4), "detect @ trigger")

let mWiki = GofastrBlockTriggerEngine.detect(in: "See [[Launch Pl" as NSString, cursorLocation: 15, triggers: trigs)
expect(mWiki?.trigger.prefix == "[[" && mWiki?.query == "Launch Pl" && mWiki?.replaceRange == NSRange(location: 4, length: 11), "detect [[ trigger with space")

let mClosedWiki = GofastrBlockTriggerEngine.detect(in: "See [[Launch]] more" as NSString, cursorLocation: 19, triggers: trigs)
expect(mClosedWiki == nil, "closed [[ ]] does not match")

let mMidWord = GofastrBlockTriggerEngine.detect(in: "email@host" as NSString, cursorLocation: 10, triggers: trigs)
expect(mMidWord == nil, "mid-word @ does not match")

let filtered = GofastrBlockTriggerEngine.filter(items: trigs[0].items ?? [], query: "ux")
expect(filtered.count == 1 && filtered[0].id == "u1", "keyword filter matches u1")

// 6. GofastrBlockTokenCodec serialize, tokenRanges & atomic range expansion.
let attr = NSMutableAttributedString(string: "Hi ")
let tok1 = NSAttributedString(string: "\u{2009}@Alice\u{2009}", attributes: [
    .blockEditorTokenInsertText: "[@Alice](user:u1)",
    .blockEditorTokenID: "id-1"
])
let tok2 = NSAttributedString(string: "\u{2009}@Alice\u{2009}", attributes: [
    .blockEditorTokenInsertText: "[@Alice](user:u1)",
    .blockEditorTokenID: "id-2"
])
attr.append(tok1)
attr.append(tok2)
attr.append(NSAttributedString(string: " done"))
expect(GofastrBlockTokenCodec.serialize(attr) == "Hi [@Alice](user:u1)[@Alice](user:u1) done", "adjacent identical-wire tokens serialize separately")
let tRanges = GofastrBlockTokenCodec.tokenRanges(in: attr)
expect(tRanges.count == 2 && tRanges[0] == NSRange(location: 3, length: 8) && tRanges[1] == NSRange(location: 11, length: 8), "token ranges distinct")
let expanded = GofastrBlockTokenCodec.expandedRange(in: attr, intersecting: NSRange(location: 10, length: 1))
expect(expanded == NSRange(location: 3, length: 8), "backspacing last char of token expands to full token")
let mInsideToken = GofastrBlockTriggerEngine.detect(in: attr.string as NSString, tokenRanges: tRanges, cursorLocation: 9, triggers: trigs)
expect(mInsideToken == nil, "trigger detection ignores ranges overlapping tokens")

// Pictures and tables: the same vectors as the Go codec.
func describe(_ markdown: String) -> String {
    let U = "\u{1f}", R = "\u{1e}", C = "\u{1d}", W = "\u{1c}"
    var out = ""
    let blocks = GofastrBlockMarkdown.parse(markdown, maxBlocks: 0)
    for b in blocks {
        out += "B" + U + b.kind.rawValue + U + b.text + R
        if b.kind == .picture, let p = GofastrBlockPicture.parse(b.text) {
            out += "P" + U + p.alt + U + p.address + U + p.title + U + p.markdown + R
        }
        if b.kind == .table, let t = GofastrBlockTable.parse(b.text) {
            out += "T" + U + t.header.joined(separator: C) + U + t.align.joined(separator: C) + U
                + t.rows.map { $0.joined(separator: C) }.joined(separator: W) + U + t.markdown + R
        }
    }
    return out + "R" + U + GofastrBlockMarkdown.render(blocks)
}
let vectors: [(String, String)] = [
` + vectorLiterals("    (", ", ", "),", swiftEscape) + `]
for (markdown, want) in vectors {
    expect(describe(markdown) == want, "codec differs from Go for \(markdown.debugDescription)")
}

let stored = "![a \\[b\\]](<x y.png>   'T')\n\na|b\n-|:-:\n1 \\| one|2|3\nlast\n\n- ![in](list.png)"
let storedBlocks = GofastrBlockMarkdown.parse(stored)
expect(GofastrBlockMarkdown.render(storedBlocks) == stored, "untouched pictures and tables are stored byte for byte")
expect(storedBlocks.map { $0.kind } == [.picture, .table, .bullet], "kinds of pictures and tables")
expect(!GofastrBlockKind.picture.takesText && !GofastrBlockKind.table.takesText && GofastrBlockKind.quote.takesText, "takesText")
var grid = GofastrBlockTable.parse(storedBlocks[1].text)!
expect(grid.columns == 3 && grid.rows.count == 2 && grid.cell(1, 0) == "1 | one" && grid.cell(2, 0) == "last", "table cells")
expect(grid.cellLabel(0, 1) == "Column 2 header" && grid.cellLabel(1, 1) == "Row 2, column 2, b" && grid.cellLabel(2, 2) == "Row 3, column 3", "cell labels")
grid.setCell(0, 2, "c | d")
expect(grid.addRow(at: 2) && grid.addColumn(at: 1) && grid.columns == 4 && grid.rows.count == 3, "add row and column")
grid.setCell(3, 0, "new")
grid.align[1] = "right"
expect(grid.deleteRow(2) && !grid.deleteRow(0) && !grid.deleteRow(9), "delete row keeps the header")
expect(grid.markdown == "| a |  | b | c \\| d |\n| --- | ---: | :---: | --- |\n| 1 \\| one |  | 2 | 3 |\n| new |  |  |  |", "clean table: \(grid.markdown)")
expect(grid.deleteColumn(1) && grid.deleteColumn(0) && grid.deleteColumn(0) && !grid.deleteColumn(0) && grid.columns == 1, "the last column stays")
var full = GofastrBlockTable.parse(GofastrBlockTable.empty)!
expect(full.columns == 3 && full.rows.count == 2, "new table is 3 by 3")
while full.addColumn(at: 0) {}
while full.addRow(at: 0) {}
expect(full.columns == GofastrBlockTable.maximumColumns && full.rows.count + 1 == GofastrBlockTable.maximumRows, "table bounds")
expect(GofastrBlockTable.parse(full.markdown) != nil, "a full table is still a table")
var shot = GofastrBlockPicture.parse(storedBlocks[0].text)!
expect(shot.alt == "a [b]" && shot.address == "x y.png" && shot.title == "T", "picture parts")
shot.alt = "new ]"
expect(shot.markdown == "![new \\]](<x y.png> \"T\")", "edited alt: \(shot.markdown)")

let withUploader = try GofastrBlockEditorDocument.decode("{\"id\":\"doc-1\",\"pictureSession\":\"blu-0123\"}")
expect(withUploader.canAddPictures, "a session with an uploader takes pictures")
func takesPictures(_ json: String) -> Bool { (try? GofastrBlockEditorDocument.decode(json))?.canAddPictures ?? false }
expect(!takesPictures("{\"id\":\"doc-1\",\"pictureSession\":\"blu-0123\",\"readOnly\":true}"), "read-only takes none")
expect(!takesPictures("{\"id\":\"doc-1\",\"pictureSession\":\"blp-0123\"}"), "a session without uploader takes none")
expect(!takesPictures("{\"id\":\"doc-1\"}"), "no session takes none")
expect((try? GofastrBlockEditorDocument.decode("{\"id\":\"doc-1\",\"pictureSession\":\"https://example.test/x\"}")) == nil, "a URL is no picture session")

expect(GofastrBlockPictureRules.fit(width: 4000, height: 3000, within: 2048) == (2048, 1536), "fit within")
expect(GofastrBlockPictureRules.fit(width: 10, height: 20, within: 2048) == (10, 20), "small pictures keep their size")
func fitted(_ width: CGFloat, _ height: CGFloat, scale: CGFloat? = nil) -> (CGFloat, CGFloat) {
    let size = GofastrBlockPictureRules.fitted(CGSize(width: width, height: height), in: CGSize(width: 350, height: 600), displayScale: scale)
    return (size.width, size.height)
}
expect(fitted(100, 2000, scale: 3) == (30, 600), "the height cap scales both edges")
expect(fitted(60, 120, scale: 3) == (20, 40), "inline pixels need no enlargement")
expect(fitted(60, 120) == (300, 600), "the viewer can enlarge a small picture")
expect(fitted(2000, 1000) == (350, 175), "the width cap scales both edges")
expect(fitted(0, 0) == (0, 0), "no fit without a picture")
expect(GofastrBlockPictureRules.name("IMG 0042.HEIC") == "IMG 0042.jpg" && GofastrBlockPictureRules.name("../") == "picture.jpg"
    && GofastrBlockPictureRules.name("a/b:c.png") == "a b c.jpg" && GofastrBlockPictureRules.name(nil) == "picture.jpg", "picture name")
expect(GofastrBlockPictureRules.uploaded("{\"ok\":true,\"address\":\"/f/1.jpg\",\"alt\":\"A\"}").map { $0.address + $0.alt } == "/f/1.jpgA", "upload answer")
expect(GofastrBlockPictureRules.uploaded("{\"ok\":false,\"address\":\"/f/1.jpg\"}") == nil && GofastrBlockPictureRules.uploaded("{\"ok\":true,\"address\":\" \"}") == nil
    && GofastrBlockPictureRules.uploaded("") == nil, "refused upload answers")

var remembered = GofastrPictureMemory<String>(maxCount: 3, maxBytes: 100)
let seen: Set<String> = ["a"]
expect(remembered.put("a", "A", bytes: 10, onScreen: seen).isEmpty && remembered.put("b", "B", bytes: 10, onScreen: seen).isEmpty
    && remembered.put("c", "C", bytes: 10, onScreen: seen).isEmpty, "room for three")
expect(remembered.get("b") == "B", "get")
expect(remembered.put("d", "D", bytes: 10, onScreen: seen) == ["c"] && remembered.count == 3, "the one used longest ago goes, not the one on screen")
expect(remembered.put("e", "E", bytes: 85, onScreen: seen) == ["b", "d"] && remembered.bytes == 95, "bytes are bounded too")
remembered.clear()
expect(remembered.count == 0 && remembered.bytes == 0 && remembered.peek("a") == nil, "clear")
`
	mustErr(t, os.WriteFile(mainFile, []byte(harness), 0o600))
	bin := filepath.Join(dir, "fixture")
	compExt := filepath.Join("..", "..", "render", "ios", "GofastrComponentExtensions.swift")
	if output, err := exec.Command(swiftc, "-o", bin, mainFile, compExt, "GofastrBlockEditor.swift").CombinedOutput(); err != nil {
		t.Fatalf("compile Foundation fixture: %v\n%s", err, output)
	}
	if output, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("run Foundation fixture: %v\n%s", err, output)
	}
}

const blockEditorUIKitSupport = `import UIKit

final class BlockEditorChecksApp: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = BlockEditorChecksScene.self
        return configuration
    }
}

final class BlockEditorChecksScene: UIResponder, UIWindowSceneDelegate {
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        RunLoop.main.perform {
            runChecks(EditorDriver(window: UIWindow(windowScene: scene as! UIWindowScene)))
            exit(failures == 0 ? EXIT_SUCCESS : EXIT_FAILURE)
        }
    }
}

@main
enum BlockEditorChecks {
    static func main() {
        UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(BlockEditorChecksApp.self))
    }
}

var failures = 0

func check(_ ok: Bool, _ message: String) {
    if !ok { fputs("FAIL: \(message)\n", stderr); failures += 1 }
}

struct SavedText { let session, revision, title, markdown: String }

final class EditorPage: UIViewController {
    var disappearances = 0
    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        disappearances += 1
    }
}

final class EditorDriver {
    let window: UIWindow
    let views = MobileComponentViews(compact: false)
    let lock = NSLock()
    private var recorded: [SavedText] = []
    private var left: [SavedText] = []
    private var answer = "{\"ok\":true}"

    var saves: [SavedText] {
        lock.lock()
        defer { lock.unlock() }
        return recorded
    }

    /// What closed editors handed over.
    var leaves: [SavedText] {
        lock.lock()
        defer { lock.unlock() }
        return left
    }

    init(window: UIWindow) {
        self.window = window
        GofastrBlockEditorComponent.bridge = IOSBlockEditorBridge(
            save: { [unowned self] session, revision, title, markdown in
                self.lock.lock()
                defer { self.lock.unlock() }
                self.recorded.append(SavedText(session: String(session.prefix { $0 != "." }), revision: revision, title: title, markdown: markdown))
                return self.answer
            },
            leave: { [unowned self] session, revision, title, markdown in
                self.lock.lock()
                defer { self.lock.unlock() }
                self.left.append(SavedText(session: session, revision: revision, title: title, markdown: markdown))
                return self.answer
            },
            cancel: { _ in }
        )
        MobileComponentExtensions.install([GofastrBlockEditorComponent.self])
        let controller = EditorPage()
        window.rootViewController = controller
        window.makeKeyAndVisible()
        views.frame = controller.view.bounds
        controller.view.addSubview(views)
    }

    func show(_ markdown: String, revision: String? = nil, id: String = "doc-shared", title: String = "Shared", extra: [String: Any] = [:]) {
        var document: [String: Any] = ["id": id, "title": title, "markdown": markdown, "saveSession": "blk-revision0001"]
        document["revision"] = revision
        document.merge(extra) { $1 }
        let payload = String(data: try! JSONSerialization.data(withJSONObject: document, options: .sortedKeys), encoding: .utf8)!
        let component: [String: Any] = ["id": "editor", "name": GofastrBlockEditorComponent.name, "payload": payload]
        let decoded = try! JSONDecoder().decode(MobileComponent.self, from: JSONSerialization.data(withJSONObject: component))
        views.reconcile([decoded])
        window.layoutIfNeeded()
    }

    func all(_ view: UIView) -> [UIView] {
        ((view as? UIStackView)?.arrangedSubviews ?? view.subviews).flatMap { [$0] + all($0) }
    }

    func identified(_ prefix: String) -> [UIView] {
        all(views).filter { $0.accessibilityIdentifier?.hasPrefix(prefix) == true }
    }

    var title: UITextView { identified("gofastr.blockeditor.title")[0] as! UITextView }
    var areas: [UITextView] { identified("gofastr.blockeditor.block.").compactMap { $0 as? UITextView } }
    var texts: [String] { areas.map { $0.text } }
    var focused: Int? { areas.firstIndex { $0.isFirstResponder } }
    var status: String { identified("gofastr.blockeditor.status")[0].accessibilityValue ?? "" }

    func focus(_ index: Int, cursor: Int) {
        check(areas[index].becomeFirstResponder(), "block \(index) must take focus")
        areas[index].selectedRange = NSRange(location: cursor, length: 0)
    }

    /// Opens a new document, so nothing is left from the one before.
    func open(_ id: String, _ markdown: String, extra: [String: Any] = [:]) {
        window.endEditing(true)
        settle()
        show(markdown, revision: "v1", id: id, extra: extra)
    }

    func type(_ text: String, in index: Int) {
        focus(index, cursor: (areas[index].text as NSString).length)
        areas[index].insertText(text)
    }

    func settle(_ seconds: TimeInterval = 0.05) {
        RunLoop.main.run(until: Date().addingTimeInterval(seconds))
    }

    func wait(_ message: String, for ready: () -> Bool) {
        let limit = Date().addingTimeInterval(10)
        while !ready() && Date() < limit { settle(0.01) }
        check(ready(), message)
    }

    func tap(_ identifier: String) {
        guard let button = identified(identifier).first as? UIControl else { return check(false, "no control \(identifier)") }
        button.sendActions(for: .touchUpInside)
    }

    func answer(with reply: String) {
        lock.lock()
        answer = reply
        lock.unlock()
    }

    /// Saves, running arriving while Go still holds the reply.
    func save(answer: String, arriving: () -> Void = {}) {
        let before = saves.count
        lock.lock()
        self.answer = answer
        tap("gofastr.blockeditor.save")
        check(status == "Saving…", "a save must start, status \(status)")
        arriving()
        lock.unlock()
        wait("the save must finish") { saves.count == before + 1 && status != "Saving…" }
    }
}
`

func TestUIKitEditorRevisions(t *testing.T) {
	t.Parallel()
	const program = `
func runChecks(_ editor: EditorDriver) {
    // A clean editor shows the newer text and follows the focused block.
    editor.show("One\n\nTwo", revision: "r1")
    editor.focus(1, cursor: 2)
    editor.show("Zero\n\nOne\n\nTwo", revision: "r2")
    check(editor.texts == ["Zero", "One", "Two"], "clean editor shows r2, got \(editor.texts)")
    check(editor.focused == 2, "focus follows its block, got \(String(describing: editor.focused))")
    check(editor.areas[2].selectedRange == NSRange(location: 2, length: 0), "cursor keeps its offset, got \(editor.areas[2].selectedRange)")
    check(editor.status == "Saved", "clean status, got \(editor.status)")

    // An edited one keeps its text and saves against the text it started from.
    editor.areas[2].selectedRange = NSRange(location: 3, length: 0)
    editor.areas[2].insertText(" mine")
    check(editor.texts == ["Zero", "One", "Two mine"] && editor.status == "Unsaved changes", "typed text, got \(editor.texts) \(editor.status)")
    let typing = editor.areas[2]
    editor.show("Theirs", revision: "r3")
    check(editor.texts == ["Zero", "One", "Two mine"], "unsaved text stays, got \(editor.texts)")
    check(editor.areas[2] === typing && typing.isFirstResponder, "a refresh must not rebuild an edited editor")
    check(editor.status == "Newer version available", "outdated status, got \(editor.status)")
    editor.save(answer: "{\"ok\":true,\"revision\":\"r4\"}")
    check(editor.saves.last?.revision == "r2", "the save carries r2, got \(String(describing: editor.saves.last))")
    check(editor.saves.last?.markdown == "Zero\n\nOne\n\nTwo mine", "the save carries the edited text")
    check(editor.status == "Saved", "saved status, got \(editor.status)")

    // The next save starts from the revision the last one returned.
    editor.save(answer: "{\"ok\":false,\"error\":\"offline\"}")
    check(editor.saves.last?.revision == "r4", "the next save carries r4, got \(String(describing: editor.saves.last))")
    check(editor.status == "Save failed", "failed status, got \(editor.status)")

    // A save that landed without an answer: the app sends the same text back.
    editor.areas[0].selectedRange = NSRange(location: 4, length: 0)
    editor.areas[0].insertText("!")
    editor.show("Zero!\n\nOne\n\nTwo mine", revision: "r5")
    check(editor.status == "Saved", "the app's copy matches, got \(editor.status)")
    editor.save(answer: "{\"ok\":true}")
    check(editor.saves.last?.revision == "r5", "the matching text moves the revision, got \(String(describing: editor.saves.last))")

    // The cursor stays inside a shorter block that takes the same position.
    editor.focus(2, cursor: 8)
    editor.show("Zero!\n\nOne\n\nTwo", revision: "r6")
    check(editor.focused == 2 && editor.areas[2].selectedRange == NSRange(location: 3, length: 0), "cursor clamps to the shorter block, got \(editor.areas[2].selectedRange)")

    // Without revisions a focused editor keeps its text; an unfocused one does not.
    editor.show("One\n\nTwo", id: "doc-plain")
    editor.focus(1, cursor: 1)
    editor.show("Zero\n\nOne\n\nTwo", id: "doc-plain")
    check(editor.texts == ["One", "Two"], "a focused editor keeps its text, got \(editor.texts)")
    check(editor.focused == 1 && editor.areas[1].selectedRange == NSRange(location: 1, length: 0), "focus and cursor stay")
    check(editor.status == "Saved", "no notice without revisions, got \(editor.status)")
    editor.window.endEditing(true)
    editor.show("Zero\n\nOne", id: "doc-plain")
    check(editor.texts == ["Zero", "One"], "an unfocused editor shows new text, got \(editor.texts)")
    print("PASS: block editor revisions")
}
`
	runBlockEditorCatalyst(t, program, "PASS: block editor revisions")
}

func TestUIKitEditorPicturesAndTables(t *testing.T) {
	t.Parallel()
	const program = `
func runChecks(_ e: EditorDriver) {
    let lock = NSLock()
    var asked: [String] = []
    var sent: [(name: String, data: Data)] = []
    var cancelled = 0
    var holds = false
    let gate = DispatchSemaphore(value: 0)
    func locked<T>(_ read: () -> T) -> T {
        lock.lock()
        defer { lock.unlock() }
        return read()
    }
    func png(_ width: Int, _ height: Int) -> Data {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        return UIGraphicsImageRenderer(size: CGSize(width: width, height: height), format: format).pngData { context in
            UIColor.systemTeal.setFill()
            context.fill(CGRect(x: 0, y: 0, width: width, height: height))
        }
    }
    let wide = png(400, 200)
    let thin = png(12, 1800)
    GofastrBlockEditorComponent.bridge?.loadPicture = { _, _, address in
        locked { asked.append(address) }
        if address == "/files/a.png" { return (wide, false) }
        if address == "/files/thin.png" { return (thin, false) }
        return (nil, address != "/files/down.png")
    }
    GofastrBlockEditorComponent.bridge?.uploadPicture = { _, _, name, data in
        let wait = locked { () -> Bool in
            sent.append((name, data))
            return holds
        }
        if wait { gate.wait() }
        return "{\"ok\":true,\"address\":\"/files/new 1.jpg\",\"alt\":\"A photo\"}"
    }
    GofastrBlockEditorComponent.bridge?.cancelPicture = { _, _ in locked { cancelled += 1 } }
    func pictures() -> [UIView] { e.identified("gofastr.blockeditor.picture").filter { $0.accessibilityIdentifier == "gofastr.blockeditor.picture" } }
    func labels() -> [String] { pictures().map { $0.accessibilityLabel ?? "" } }
    func shown(_ identifier: String) -> [UIControl] { e.identified(identifier).filter { !$0.isHidden }.compactMap { $0 as? UIControl } }
    func cell(_ row: Int, _ column: Int) -> UITextField? { e.identified("gofastr.blockeditor.table.cell.\(row).\(column)").first as? UITextField }
    func write(_ text: String, _ row: Int, _ column: Int) {
        guard let field = cell(row, column) else { return check(false, "no cell \(row) \(column)") }
        check(field.becomeFirstResponder(), "cell \(row) \(column) must take focus")
        field.text = text
        field.sendActions(for: .editingChanged)
    }
    let table = "a|b\n-|:-:\n1 \\| one|2|3\nlast"
    let source = "![First \\[one\\]](</files/a.png>   'T')\n\nText\n\n![Down](/files/down.png)\n\n![Elsewhere](https://other.example/x.png)\n\n" + table

    // Without a picture session nothing is asked for and the alt text shows.
    e.open("plain", source)
    e.settle(0.3)
    check(labels() == ["Picture: First [one]", "Picture: Down", "Picture: Elsewhere"], "alt text without a session, got \(labels())")
    check(locked { asked.isEmpty }, "nothing is loaded without a session")
    check(e.texts == ["Text"], "pictures and tables are not text blocks, got \(e.texts)")
    func commands() -> [UIButton] { shown("gofastr.blockeditor.picture.actions").compactMap { $0 as? UIButton } }
    func command(_ id: String) -> UIAction? {
        commands().first?.menu?.children.compactMap { $0 as? UIAction }.first { $0.identifier.rawValue == "gofastr.blockeditor.picture." + id }
    }
    check(command("alt") != nil && command("replace") == nil, "no replace without an uploader")
    // Without an uploader a picture on the clipboard is not offered for pasting.
    UIPasteboard.general.image = UIImage(data: png(3000, 1500))
    e.focus(0, cursor: 0)
    check(!e.areas[0].canPerformAction(#selector(UIResponderStandardEditActions.paste(_:)), withSender: nil), "no paste of a picture without an uploader")
    // Untouched pictures and tables are saved byte for byte.
    e.type("!", in: 0)
    e.save(answer: "{\"ok\":true}")
    check(e.saves.last?.markdown == source.replacingOccurrences(of: "Text", with: "Text!"), "untouched blocks changed: \(String(describing: e.saves.last?.markdown))")

    // With a session the pictures on screen load through Go, once.
    let extra: [String: Any] = ["pictureSession": "blu-0123456789abcdef"]
    e.open("pics", source, extra: extra)
    e.wait("pictures must load, got \(labels())") {
        labels() == ["First [one]", "Picture: Down, picture could not be loaded", "Picture: Elsewhere"]
    }
    check(locked { asked.sorted() } == ["/files/a.png", "/files/down.png", "https://other.example/x.png"], "asked Go for \(locked { asked })")
    check(pictures()[0].accessibilityTraits.contains(.button) && !pictures()[2].accessibilityTraits.contains(.button), "only a loaded picture opens")
    let first = pictures()[0]
    if let actions = commands().first {
        let place = actions.convert(actions.bounds, to: first)
        check(actions.showsMenuAsPrimaryAction && actions.accessibilityLabel == "Picture actions" && actions.accessibilityValue == "First [one]", "a menu for this picture")
        check(place.width >= 44 && place.height >= 44 && first.bounds.contains(CGPoint(x: place.midX, y: place.midY)), "menu anchored on its picture: \(place) in \(first.bounds)")
        check(command("replace")?.title == "Replace picture" && command("alt")?.title == "Edit alt text", "the uploader enables Replace")
        check(command("up")?.attributes.contains(.disabled) == true && command("down")?.attributes.contains(.disabled) == false && command("delete")?.attributes.contains(.destructive) == true, "menu actions respect position and deletion")
    } else { check(false, "the picture needs a menu") }
    e.show(source + "\n\nAdded elsewhere.", revision: "v2", id: "pics", extra: extra)
    e.settle(0.3)
    check(pictures().first === first && locked { asked.count } == 3, "a refresh must not reload pictures, asked \(locked { asked })")
    check(shown("gofastr.blockeditor.picture.retry").count == 1, "one picture offers Try again")
    shown("gofastr.blockeditor.picture.retry").first?.sendActions(for: .touchUpInside)
    e.wait("Try again asks once more") { locked { asked.count } == 4 }

    // A tap opens the picture large, with a way to zoom and to close.
    (first as? UIControl)?.sendActions(for: .touchUpInside)
    let page = e.window.rootViewController as! EditorPage
    e.wait("the picture must open") { page.presentedViewController?.viewIfLoaded?.window != nil && page.transitionCoordinator == nil }
    let viewer = page.presentedViewController
    check(page.disappearances == 0 && first.window != nil, "the host disposes the editor if the viewer makes it disappear")
    let large = viewer.map { e.all($0.view) } ?? []
    check(large.contains { $0.accessibilityIdentifier == "gofastr.blockeditor.viewer.picture" && $0.accessibilityLabel == "First [one]" }, "the large picture has the alt text")
    check(large.contains { $0.accessibilityLabel == "Zoom in" } && large.contains { $0.accessibilityLabel == "Close picture" }, "zoom and close buttons")
    (large.first { $0.accessibilityLabel == "Close picture" } as? UIControl)?.sendActions(for: .touchUpInside)
    e.wait("the picture must close") { page.presentedViewController == nil }

    // Table cells are edited in place, and Next after the last cell adds a row.
    check(cell(1, 0)?.text == "1 | one" && cell(2, 0)?.text == "last" && cell(1, 1)?.textAlignment == .center, "table cells")
    check(cell(0, 1)?.accessibilityLabel == "Column 2 header" && cell(1, 1)?.accessibilityLabel == "Row 2, column 2, b", "cell labels")
    write("c | d", 0, 2)
    check(cell(2, 2)?.accessibilityLabel == "Row 3, column 3, c | d", "a header names its cells, got \(String(describing: cell(2, 2)?.accessibilityLabel))")
    if let last = cell(2, 2) {
        check(last.becomeFirstResponder(), "the last cell must take focus")
        _ = last.delegate?.textFieldShouldReturn?(last)
    }
    e.settle()
    check(cell(3, 0)?.isFirstResponder == true && cell(3, 2) != nil, "Next after the last cell adds a row")
    // Text that is still being composed is kept when a button changes the table.
    cell(3, 0)?.setMarkedText("new", selectedRange: NSRange(location: 3, length: 0))
    check(cell(3, 0)?.markedTextRange != nil, "the cell must be composing")
    e.tap("gofastr.blockeditor.table.add_row")
    e.settle()
    check(cell(4, 0)?.isFirstResponder == true && cell(3, 0)?.text == "new", "composed text survives Add row, got \(String(describing: cell(3, 0)?.text))")
    check(cell(1, 1)?.becomeFirstResponder() == true, "a middle cell must take focus")
    e.tap("gofastr.blockeditor.table.add_column")
    e.settle()
    check(cell(1, 2)?.isFirstResponder == true && cell(0, 3)?.text == "c | d", "a column is added after the active one")
    e.tap("gofastr.blockeditor.table.delete_row")
    e.settle()
    e.window.endEditing(true)
    e.save(answer: "{\"ok\":true}")
    let clean = "| a | b |  | c \\| d |\n| --- | :---: | --- | --- |\n| last |  |  |  |\n| new |  |  |  |\n|  |  |  |  |"
    check(e.saves.last?.markdown == source.replacingOccurrences(of: table, with: clean) + "\n\nAdded elsewhere.", "edited table: \(String(describing: e.saves.last?.markdown))")

    // The lines of a table follow light and dark.
    for style in [UIUserInterfaceStyle.dark, .light] {
        e.window.overrideUserInterfaceStyle = style
        e.settle(0.2)
        let line = UIColor.tertiaryLabel.resolvedColor(with: UITraitCollection(userInterfaceStyle: style)).cgColor
        check(cell(1, 1)?.layer.borderColor == line, "table lines for style \(style.rawValue), got \(String(describing: cell(1, 1)?.layer.borderColor))")
    }
    e.window.overrideUserInterfaceStyle = .unspecified

    // The page scrolls to the cell being edited: when it takes focus, when the keyboard
    // has taken its space and on the next letter. Other cells and readers are left alone.
    let home = e.views.superview!
    let frame = e.views.frame
    final class ReaderScroll: UIScrollView {
        var held = false
        override var isDragging: Bool { held }
    }
    let scroll = ReaderScroll(frame: CGRect(x: 0, y: 0, width: 390, height: 300))
    e.window.rootViewController!.view.addSubview(scroll)
    scroll.addSubview(e.views)
    e.views.frame = CGRect(x: 0, y: 0, width: 390, height: 1600)
    scroll.contentSize = CGSize(width: 390, height: 1900)
    e.window.layoutIfNeeded()
    func shows(_ row: Int) -> Bool {
        guard let field = cell(row, 0) else { return false }
        let place = field.convert(field.bounds, to: scroll)
        return place.minY >= scroll.bounds.minY && place.maxY <= scroll.bounds.maxY
    }
    scroll.contentOffset = .zero
    e.settle(0.2)
    check(!shows(2), "the table must start below the visible part")
    NotificationCenter.default.post(name: UIResponder.keyboardDidShowNotification, object: nil)
    e.settle(0.2)
    check(scroll.contentOffset.y == 0, "a keyboard for something else must not scroll to a table")
    check(cell(2, 0)?.becomeFirstResponder() == true, "the cell must take focus")
    e.settle(0.2)
    check(shows(2), "a cell that takes focus is shown, got \(scroll.contentOffset)")
    if let field = cell(2, 0) { scroll.contentOffset.y = field.convert(field.bounds, to: scroll).maxY - 300 }
    scroll.frame.size.height = 160
    e.settle(0.2)
    check(!shows(2), "the smaller page must cover the cell")
    NotificationCenter.default.post(name: UIResponder.keyboardDidShowNotification, object: nil)
    e.settle(0.2)
    check(shows(2) && scroll.contentOffset.x == 0, "the cell stays above the keyboard, got \(scroll.contentOffset)")
    // A rotation moves the page by itself.
    scroll.contentOffset = .zero
    NotificationCenter.default.post(name: UIResponder.keyboardDidShowNotification, object: nil)
    e.settle(0.2)
    check(shows(2), "the cell comes back after the page moved by itself, got \(scroll.contentOffset)")
    scroll.held = true
    scroll.contentOffset = .zero
    scroll.held = false
    e.settle(0.2)
    check(!shows(2), "someone can scroll away from the cell")
    NotificationCenter.default.post(name: UIResponder.keyboardDidShowNotification, object: nil)
    e.settle(0.2)
    check(scroll.contentOffset.y == 0, "a keyboard that comes back leaves someone reading elsewhere, got \(scroll.contentOffset)")
    cell(2, 0)?.insertText("x")
    e.settle(0.2)
    check(shows(2), "typing brings the cell back, got \(scroll.contentOffset)")
    scroll.contentOffset = .zero
    NotificationCenter.default.post(name: UIResponder.keyboardDidShowNotification, object: nil)
    e.settle(0.2)
    check(shows(2), "after typing the cell stays with the keyboard again, got \(scroll.contentOffset)")
    cell(2, 0)?.deleteBackward()
    // A new column can start past the right edge, with its row on screen.
    scroll.frame.size.width = 300
    e.views.frame.size.width = 300
    e.window.layoutIfNeeded()
    e.window.endEditing(true)
    for _ in 0..<2 {
        e.tap("gofastr.blockeditor.table.add_column")
        e.settle(0.2)
    }
    check(cell(2, 2)?.isFirstResponder == true, "the last new column takes focus")
    scroll.contentOffset = .zero
    NotificationCenter.default.post(name: UIResponder.keyboardDidShowNotification, object: nil)
    e.settle(0.2)
    check(shows(2), "a cell in a new column is shown, got \(scroll.contentOffset)")
    for _ in 0..<2 {
        e.tap("gofastr.blockeditor.table.delete_column")
        e.settle(0.2)
    }
    e.window.endEditing(true)
    home.addSubview(e.views)
    e.views.frame = frame
    scroll.removeFromSuperview()
    e.window.layoutIfNeeded()

    // A pasted picture is sent as a JPEG of at most 2048 pixels, and written only once it has an address.
    locked { holds = true }
    UIPasteboard.general.image = UIImage(data: png(3000, 1500))
    e.focus(0, cursor: 0)
    check(e.areas[0].canPerformAction(#selector(UIResponderStandardEditActions.paste(_:)), withSender: nil), "a picture can be pasted with an uploader")
    e.areas[0].paste(nil)
    e.wait("the pasted picture must be sent") { locked { sent.count } == 1 }
    check(labels().count == 4 && labels()[1].hasPrefix("Picture: no description"), "the new block stands below the text, got \(labels())")
    e.type("?", in: 0)
    e.save(answer: "{\"ok\":true}")
    check(e.saves.last?.markdown.contains("new 1") == false && e.saves.last?.markdown.contains("Text?\n\n![Down]") == true, "a save during the upload: \(String(describing: e.saves.last?.markdown))")
    gate.signal()
    e.wait("the picture must be added, got \(labels())") { labels().count == 4 && labels()[1] == "A photo" }
    let upload = locked { sent[0] }
    let size = UIImage(data: upload.data)?.size
    check(upload.name == "picture.jpg" && size == CGSize(width: 2048, height: 1024), "sent \(upload.name) \(String(describing: size))")
    check(upload.data.prefix(3) == Data([0xff, 0xd8, 0xff]), "the picture is sent as a JPEG")
    check(!locked { asked.contains("/files/new 1.jpg") }, "the picture that was sent is not loaded again")
    check(e.status == "Unsaved changes", "an added picture is a change, status \(e.status)")
    e.save(answer: "{\"ok\":true}")
    check(e.saves.last?.markdown.contains("Text?\n\n![A photo](</files/new 1.jpg>)\n\n![Down]") == true, "saved picture: \(String(describing: e.saves.last?.markdown))")

    // Leaving the document ends an upload that still runs. Its picture is not added.
    e.areas[0].paste(nil)
    e.wait("the second picture must be sent") { locked { sent.count } == 2 }
    let before = locked { cancelled }
    e.open("ro", source, extra: ["pictureSession": "blu-0123456789abcdef", "readOnly": true])
    e.wait("leaving must cancel the upload") { locked { cancelled } > before }
    gate.signal()
    e.settle(0.3)
    check(pictures().count == 3, "the unfinished picture is gone, got \(labels())")
    // A read-only document shows pictures and tables without ways to change them.
    check(cell(1, 0)?.isUserInteractionEnabled == false && cell(1, 0)?.text == "1 | one", "read-only cells")
    check(commands().isEmpty, "read-only pictures have no edit menu")

    e.open("commands", "![Thin](/files/thin.png)\n\n![Wide](/files/a.png)", extra: extra)
    e.wait("both pictures must load") { labels() == ["Thin", "Wide"] }
    e.window.layoutIfNeeded()
    if let thin = pictures().first, let menu = commands().first, let owner = thin.superview {
        let button = menu.convert(menu.bounds, to: owner)
        let center = CGPoint(x: thin.frame.midX, y: thin.frame.midY)
        check(!button.intersects(thin.frame) && owner.hitTest(center, with: nil) === thin, "a narrow image must retain its own tap target")
    } else { check(false, "a narrow picture needs its menu") }
    func perform(_ name: String) {
        guard let action = command(name) else { return check(false, "missing action \(name)") }
        let sender = UIControl()
        sender.addAction(action, for: .touchUpInside)
        sender.sendActions(for: .touchUpInside)
    }
    perform("down")
    check(labels() == ["Wide", "Thin"] && command("up")?.attributes.contains(.disabled) == true, "Move picture down must move only the selected row")
    perform("delete")
    check(labels() == ["Thin"] && command("down")?.attributes.contains(.disabled) == true, "Delete must apply to the new first row")
    _ = e.title.delegate?.textView?(e.title, shouldChangeTextIn: NSRange(location: 0, length: 0), replacementText: "\n")
    check(command("up")?.attributes.contains(.disabled) == false, "inserting text above updates movement options")
    print("PASS: block editor pictures and tables")
}
`
	runBlockEditorCatalyst(t, program, "PASS: block editor pictures and tables")
}

func TestUIKitEditorPictureViewer(t *testing.T) {
	t.Parallel()
	const program = `
func runChecks(_ e: EditorDriver) {
    let page = e.window.rootViewController as! EditorPage
    let gate = DispatchSemaphore(value: 0)
    let format = UIGraphicsImageRendererFormat()
    format.scale = 1
    let tall = UIGraphicsImageRenderer(size: CGSize(width: 256, height: 1536), format: format).pngData { context in
        UIColor.systemOrange.setFill()
        context.fill(CGRect(x: 0, y: 0, width: 256, height: 1536))
    }
    GofastrBlockEditorComponent.bridge?.loadPicture = { session, _, _ in
        if session == "blp-new" { gate.wait() }
        if session == "blp-denied" { return (nil, true) }
        return (tall, false)
    }
    func show(_ revision: Int, _ session: String, _ markdown: String = "![Tall](a.png)", editing: Bool = false) {
        e.show(markdown, revision: "r\(revision)", id: "tall", extra: ["pictureSession": session, "readOnly": !editing])
    }
    func picture() -> UIControl? {
        e.identified("gofastr.blockeditor.picture").first { $0.accessibilityIdentifier == "gofastr.blockeditor.picture" } as? UIControl
    }
    func open() {
        e.wait("the picture must load") { picture()?.accessibilityTraits.contains(.button) == true }
        picture()?.sendActions(for: .touchUpInside)
    }
    func large() -> UIImageView? {
        guard let viewer = page.presentedViewController else { return nil }
        return e.all(viewer.view).first { $0.accessibilityIdentifier == "gofastr.blockeditor.viewer.picture" } as? UIImageView
    }
    show(1, "blp-first")
    open()
    e.wait("the viewer must appear") { large()?.window != nil && page.transitionCoordinator == nil }
    guard let viewer = page.presentedViewController, let image = large(), let scroll = image.superview as? UIScrollView,
          let first = picture() else { return check(false, "missing viewer or inline image") }
    let inline = first.bounds.size
    let fit = image.frame
    check(inline.height <= 0.8 * e.window.bounds.height + 1 && abs(inline.width * 6 - inline.height) < 2, "tall inline picture fits: \(inline)")
    check(abs(fit.height - scroll.bounds.height) < 1 && abs(fit.width * 6 - fit.height) < 2 && abs(fit.midX - scroll.bounds.midX) < 1, "tall viewer fits: \(fit) in \(scroll.bounds)")
    func zoomButton(_ name: String) -> UIControl? {
        e.all(viewer.view).first { $0.accessibilityIdentifier == "gofastr.blockeditor.viewer.zoom_" + name } as? UIControl
    }
    check(zoomButton("out")?.isEnabled == false, "the fitted image is the minimum zoom")
    zoomButton("in")?.sendActions(for: .touchUpInside)
    e.wait("the zoom button enlarges the image") { abs(scroll.zoomScale - 1.5) < 0.001 && !scroll.isZooming }
    zoomButton("out")?.sendActions(for: .touchUpInside)
    e.wait("zooming back restores the fit") { scroll.zoomScale == 1 && !scroll.isZooming && image.frame == fit }
    scroll.setZoomScale(3, animated: false)
    scroll.contentOffset.y = scroll.bounds.height / 2
    let zoomed = image.frame
    let offset = scroll.contentOffset
    check(abs(zoomed.height - 3 * fit.height) < 1 && abs(zoomed.midX - scroll.bounds.midX) < 1, "zoom the image alone: \(zoomed)")
    for revision in 2...5 {
        let above = revision == 5 ? "![Duplicate](a.png)" : "Text \(revision)"
        show(revision, "blp-first", above + "\n\n![Tall](a.png)", editing: revision >= 4)
        viewer.view.setNeedsLayout()
        viewer.view.layoutIfNeeded()
        e.settle()
        check(picture()?.bounds.size == inline, "inline size changed on refresh \(revision)")
        check(page.presentedViewController === viewer && image.accessibilityLabel == "Tall" && image.frame == zoomed && scroll.contentOffset == offset, "refresh \(revision) reset the viewer")
    }
    show(6, "blp-new", "![New description](a.png)")
    e.settle()
    check(page.presentedViewController === viewer && image.image == nil && picture()?.bounds.size == inline, "renewal must clear pixels but keep the layout")
    gate.signal()
    e.wait("the new session must load the picture") { image.image != nil }
    check(image.accessibilityLabel == "New description" && image.frame == zoomed && scroll.contentOffset == offset, "renewal lost the description, zoom or pan")
    viewer.additionalSafeAreaInsets.bottom = 80
    viewer.view.layoutIfNeeded()
    check(scroll.bounds.height < fit.height && scroll.zoomScale == 3 && abs(image.frame.height - 3 * scroll.bounds.height) < 1, "resizing must refit at the current zoom")
    viewer.additionalSafeAreaInsets.bottom = 0
    viewer.view.layoutIfNeeded()
    scroll.setZoomScale(1, animated: false)
    check(image.frame == fit, "returning to fit changed its size to \(image.frame)")
    show(7, "blp-denied")
    e.wait("a denied reload closes the viewer") { page.presentedViewController == nil }
    check(image.image == nil, "denied pixels must be gone")
    show(8, "blp-first", "Text\n\n![Tall](a.png)", editing: true)
    e.focus(0, cursor: 2)
    open()
    e.wait("the editable picture must open") { large()?.window != nil && page.transitionCoordinator == nil }
    check(e.focused == nil, "the keyboard must leave the viewer clear")
    show(9, "blp-first", "Removed", editing: true)
    e.wait("a removed picture closes the viewer") { page.presentedViewController == nil }
    show(10, "blp-first")
    open()
    e.wait("the picture must reopen") { large()?.window != nil && page.transitionCoordinator == nil }
    let oldImage = large()
    e.show("![Tall](a.png)", id: "another", extra: ["pictureSession": "blp-first"])
    e.wait("a different document closes the viewer even with the same address") { page.presentedViewController == nil }
    check(oldImage?.image == nil, "the previous document must release the pixels")
    open()
    e.wait("the next viewer must appear") { large()?.window != nil && page.transitionCoordinator == nil }
    let withdrawn = large()
    e.show("![Tall](a.png)", id: "another")
    e.wait("losing the picture session must close the viewer") { page.presentedViewController == nil }
    check(withdrawn?.image == nil, "a withdrawn session must release the pixels")
    e.show("![Tall](a.png)", id: "another", extra: ["pictureSession": "blp-first"])
    open()
    let appearing = large()
    check(appearing?.image != nil, "the viewer was presenting")
    e.views.dispose()
    check(appearing?.image == nil, "disposal must clear the image even during presentation")
    e.wait("disposal must finish dismissing the viewer") { page.presentedViewController == nil }
    check(page.disappearances == 0, "presentation must not tear down the host")
    print("PASS: block editor picture viewer")
}
`
	runBlockEditorCatalyst(t, program, "PASS: block editor picture viewer")
}

func TestUIKitEditorKeepsTypingAcrossRevisions(t *testing.T) {
	t.Parallel()
	const program = `
func runChecks(_ e: EditorDriver) {
    let below = "Zero\n\nOne\n\nTwo"
    let newer = "Newer version available"

    // A space after a word is not in the saved text, but it is being typed.
    e.open("space", "One\n\nTwo")
    e.type(" ", in: 1)
    e.show(below, revision: "v2", id: "space")
    e.settle()
    check(e.texts == ["Zero", "One", "Two "] && e.status == "Saved", "a typed space stays beside newer text, got \(e.texts) \(e.status)")
    e.show("Zero\n\nOne\n\nOh Two", revision: "v3", id: "space")
    check(e.texts == ["Zero", "One", "Oh Two "] && e.focused == 2, "also when its own block changed, got \(e.texts)")
    e.areas[2].insertText("x")
    check(e.texts == ["Zero", "One", "Oh Two x"], "the next word follows its space, got \(e.texts)")

    for (id, space) in [("full-width-space", "\u{3000}"), ("no-break-space", "\u{00a0}")] {
        e.open(id, "東京")
        e.type(space, in: 0)
        e.show("見出し\n\n東京", revision: "v2", id: id)
        e.settle()
        check(e.texts == ["見出し", "東京" + space] && e.focused == 1, "the typed space stays in its paragraph, got \(e.texts)")
        e.areas[1].insertText("駅")
        check(e.texts == ["見出し", "東京" + space + "駅"], "the next word follows its space, got \(e.texts)")
    }

    // So is a new empty paragraph.
    e.open("enter", "One\n\nTwo")
    e.focus(1, cursor: 3)
    _ = e.areas[1].delegate?.textView?(e.areas[1], shouldChangeTextIn: NSRange(location: 3, length: 0), replacementText: "\n")
    e.show(below, revision: "v2", id: "enter")
    e.settle()
    check(e.texts == ["Zero", "One", "Two", ""] && e.focused == 3, "a new paragraph stays, got \(e.texts) \(String(describing: e.focused))")
    e.areas[3].insertText("x")
    check(e.texts == ["Zero", "One", "Two", "x"], "typing stays in the new paragraph, got \(e.texts)")

    // And a space after a word in the title.
    e.open("title-space", "One")
    check(e.title.becomeFirstResponder(), "the title must take focus")
    e.title.selectedRange = NSRange(location: 6, length: 0)
    e.title.insertText(" ")
    e.show("One more", revision: "v2", id: "title-space")
    e.settle()
    check(e.title.text == "Shared " && e.texts == ["One more"], "a space in the title stays, got [\(e.title.text ?? "")] \(e.texts)")

    // A mention keeps its token and link when a block arrives above it.
    let people: [String: Any] = ["triggers": [["prefix": "@", "items": [["id": "u1", "label": "Alice", "insertText": "[@Alice](user:u1)", "tokenLabel": "@Alice"]]]]]
    e.open("mention", "One\n\nHi", extra: people)
    e.type(" ", in: 1)
    e.areas[1].insertText("@")
    e.tap("gofastr.blockeditor.trigger.item.u1")
    e.areas[1].insertText("ok")
    e.save(answer: "{\"ok\":true,\"revision\":\"v2\"}")
    let mention = "Hi [@Alice](user:u1) ok"
    check(e.saves.last?.markdown == "One\n\n" + mention, "the mention is saved as a link, got \(String(describing: e.saves.last))")
    e.show("Zero\n\nOne\n\n" + mention, revision: "v3", id: "mention", extra: people)
    check(e.focused == 2 && e.areas[2].text.hasSuffix("ok") && !e.areas[2].text.contains("user:"), "the mention stays a token, got \(e.texts)")
    e.areas[2].insertText("X")
    e.save(answer: "{\"ok\":true,\"revision\":\"v4\"}")
    check(e.saves.last?.markdown == "Zero\n\nOne\n\n" + mention + "X", "typing stays outside the link, got \(String(describing: e.saves.last))")
    // The same cursor in a block that itself changed.
    e.show("Zero\n\nOne\n\n" + mention + "X, thanks", revision: "v5", id: "mention", extra: people)
    e.areas[2].insertText("Y")
    check(e.areas[2].text == mention + "XY, thanks", "the cursor counts the whole link, got \(e.texts)")

    // Links the app names show as their label from the start.
    let bob = "[@Bob](/person/2)"
    let named: [String: Any] = ["tokens": [["label": "@Bob", "text": bob]]]
    e.open("named", "One\n\nAsk " + bob + " today", extra: named)
    check(e.areas[1].text.contains("@Bob") && !e.areas[1].text.contains("person"), "a stored mention shows its name, got \(e.texts)")
    check(e.status == "Saved", "showing a name changes nothing, got \(e.status)")
    e.type("X", in: 1)
    e.show("One\n\nAsk " + bob + " todayX or later", revision: "v2", id: "named", extra: named)
    e.save(answer: "{\"ok\":true,\"revision\":\"v3\"}")
    check(e.saves.last?.markdown == "One\n\nAsk " + bob + " todayX", "the mention is saved as its link, got \(String(describing: e.saves.last))")
    e.show("One\n\nAsk " + bob + " todayX or later", revision: "v4", id: "named", extra: named)
    e.areas[1].insertText("Y")
    check(e.areas[1].text.hasSuffix("todayXY or later") && !e.areas[1].text.contains("person"), "the cursor stays after a mention, got \(e.texts)")

    // Suggestions open below the block being typed in, not below the document.
    e.open("tray", "One\n\nTwo", extra: people)
    e.type(" ", in: 0)
    e.areas[0].insertText("@")
    e.window.layoutIfNeeded()
    func frame(_ view: UIView) -> CGRect { view.convert(view.bounds, to: nil) }
    let tray = e.identified("gofastr.blockeditor.trigger.tray").first.map(frame) ?? .zero
    check(tray.minY >= frame(e.areas[0]).maxY && tray.maxY <= frame(e.areas[1]).minY, "suggestions sit below their block, got \(tray) between \(frame(e.areas[0])) and \(frame(e.areas[1]))")
    _ = e.areas[0].delegate?.textView?(e.areas[0], shouldChangeTextIn: NSRange(location: 5, length: 0), replacementText: "\n")
    check(e.texts == ["One @", "", "Two"], "a new block goes below its own, got \(e.texts)")
    check(e.identified("gofastr.blockeditor.trigger.tray").isEmpty, "suggestions close with a new block")

    // They stay open while someone else changes the text around them.
    func suggesting() -> Bool { !e.identified("gofastr.blockeditor.trigger.tray").isEmpty }
    e.open("suggesting", "One\n\nHi", extra: people)
    e.type(" ", in: 1)
    e.areas[1].insertText("@")
    e.save(answer: "{\"ok\":true,\"revision\":\"v2\"}")
    check(suggesting(), "suggestions stay open after a save")
    e.show("New\n\nHi @", revision: "v3", id: "suggesting", extra: people)
    check(e.texts.first == "New" && suggesting(), "suggestions stay open when another block changes, got \(e.texts)")
    e.show("New\n\nOh Hi @", revision: "v4", id: "suggesting", extra: people)
    e.window.layoutIfNeeded()
    let moved = e.identified("gofastr.blockeditor.trigger.tray").first.map(frame) ?? .zero
    check(moved.minY >= frame(e.areas[1]).maxY, "suggestions stay below their changed block, got \(moved)")
    e.show("New\n\nOh Hi", revision: "v5", id: "suggesting", extra: people)
    check(!suggesting(), "suggestions close when their prefix is gone")

    // Undoing the edit shows the text that waited.
    e.open("undone", "One\n\nTwo")
    e.type("x", in: 1)
    e.show("Two, theirs", revision: "v3", id: "undone")
    e.settle()
    check(e.texts == ["One", "Twox"] && e.status == newer, "an edit holds the newer text, got \(e.texts) \(e.status)")
    e.areas[1].deleteBackward()
    e.settle()
    check(e.texts == ["Two, theirs"] && e.status == "Saved", "the newer text shows once the edit is gone, got \(e.texts) \(e.status)")
    e.save(answer: "{\"ok\":true}")
    check(e.saves.last?.revision == "v3", "the next save starts from the shown text, got \(String(describing: e.saves.last))")

    // Text that arrives during a save is not forgotten when the save finishes.
    e.open("during", "One\n\nTwo")
    e.type("x", in: 1)
    e.save(answer: "{\"ok\":true,\"revision\":\"v2\"}") { e.show("Twox too", revision: "v3", id: "during") }
    e.settle()
    check(e.texts == ["Twox too"] && e.status == "Saved", "text from during a save shows after it, got \(e.texts) \(e.status)")
    // Nor when the save is refused.
    e.save(answer: "{\"ok\":false,\"error\":\"newer text\"}") { e.show("Twox again", revision: "v4", id: "during") }
    e.settle()
    check(e.texts == ["Twox again"], "text from during a refused save shows after it, got \(e.texts) \(e.status)")
    // The save's own text is not a newer version, even with more typed since.
    e.type(" a", in: 0)
    e.save(answer: "{\"ok\":true,\"revision\":\"v5\"}") {
        e.areas[0].insertText("b")
        e.show("Twox again a", revision: "v5", id: "during")
    }
    e.settle()
    check(e.texts == ["Twox again ab"] && e.status == "Unsaved changes", "a save's own text is not newer, got \(e.texts) \(e.status)")

    // A late answer does not undo a newer revision of the same text.
    e.open("late", "One")
    e.type("x", in: 0)
    e.save(answer: "{\"ok\":true,\"revision\":\"v2\"}") { e.show("Onex", revision: "v3", id: "late") }
    e.settle()
    e.save(answer: "{\"ok\":true,\"revision\":\"v4\"}")
    check(e.saves.last?.revision == "v3", "the next save starts from v3, got \(String(describing: e.saves.last))")
    // Another device undoing the save before its answer arrives is not hidden.
    e.type("y", in: 0)
    e.save(answer: "{\"ok\":true,\"revision\":\"v5\"}") { e.show("Onex", revision: "v6", id: "late") }
    e.settle()
    check(e.texts == ["Onex"] && e.status == "Saved", "the undone save shows, got \(e.texts) \(e.status)")

    // Composed text that a save already sent is still being composed.
    e.open("compose", "One\n\nTwo")
    e.focus(1, cursor: 3)
    e.areas[1].setMarkedText("か", selectedRange: NSRange(location: 1, length: 0))
    e.save(answer: "{\"ok\":true,\"revision\":\"v2\"}")
    e.show("Zero\n\nOne\n\nTwoか", revision: "v3", id: "compose")
    e.settle()
    check(e.texts == ["One", "Twoか"] && e.areas[1].markedTextRange != nil, "a composition goes on, got \(e.texts)")
    e.areas[1].unmarkText()
    e.window.endEditing(true)
    e.settle()
    check(e.texts == ["Zero", "One", "Twoか"], "the newer text shows after the composition, got \(e.texts)")

    // What is typed after the paragraph is gone goes into one of its own.
    e.open("divider", "One\n\nTwo")
    e.focus(1, cursor: 1)
    e.show("One\n\n---\n\nThree", revision: "v2", id: "divider")
    check(e.texts == ["One", "", "Three"] && e.focused == 1 && e.status == "Saved", "an empty paragraph takes its place, got \(e.texts) \(String(describing: e.focused)) \(e.status)")
    e.areas[1].insertText("x")
    check(e.texts == ["One", "x", "Three"], "typing leaves the other paragraphs alone, got \(e.texts)")

    // A new title keeps the title's cursor.
    e.open("title-cursor", "One")
    _ = e.title.becomeFirstResponder()
    e.title.selectedRange = NSRange(location: 2, length: 0)
    e.show("One", revision: "v2", id: "title-cursor", title: "Shared plan")
    check(e.title.text == "Shared plan" && e.title.isFirstResponder && e.title.selectedRange == NSRange(location: 2, length: 0), "title cursor, got \(e.title.selectedRange)")

    // An unchanged row keeps its selection and its undo.
    e.open("undo", "One\n\nTwo")
    e.type("x", in: 1)
    e.save(answer: "{\"ok\":true,\"revision\":\"v2\"}")
    e.areas[1].selectedRange = NSRange(location: 1, length: 2)
    let row = e.areas[1]
    e.show("Zero\n\nOne\n\nTwox", revision: "v3", id: "undo")
    check(e.areas[2] === row && row.isFirstResponder && row.selectedRange == NSRange(location: 1, length: 2), "a selection stays, got \(e.texts) \(row.selectedRange)")
    check(row.undoManager?.canUndo == true, "undo stays available")
    row.undoManager?.undo()
    check(e.texts == ["Zero", "One", "Two"] && e.status == "Unsaved changes", "undo changes only its row, got \(e.texts) \(e.status)")

    // Text added before the cursor moves it along, also past a label.
    let ana: [String: Any] = ["tokens": [["label": "@Ana", "text": "[@Ana](/person/2)"]]]
    e.open("before", "alpha [@Ana](/person/2) beta me", extra: ana)
    e.focus(0, cursor: (e.areas[0].text as NSString).length - 3)
    e.show("NEW alpha [@Ana](/person/2) beta me", revision: "v2", id: "before", extra: ana)
    e.areas[0].insertText("|")
    check(e.areas[0].text.hasPrefix("NEW alpha ") && e.areas[0].text.hasSuffix(" beta| me"), "the cursor stays with its word, got \(e.texts)")
    e.open("title-before", "One")
    check(e.title.becomeFirstResponder(), "the title must take focus")
    e.title.selectedRange = NSRange(location: 6, length: 0)
    e.show("One", revision: "v2", id: "title-before", title: "New Shared")
    check(e.title.selectedRange == NSRange(location: 10, length: 0), "the title's cursor stays with its word, got \(e.title.selectedRange)")

    // A deleted label can be undone, and typing over one too.
    e.open("label", "Ask [@Ana](/person/2) now", extra: ana)
    let label = (e.areas[0].text as NSString).range(of: "@Ana")
    let shown = e.areas[0].text!
    e.focus(0, cursor: NSMaxRange(label) + 1)
    e.areas[0].deleteBackward()
    check(e.areas[0].text == "Ask  now" && e.status == "Unsaved changes", "Backspace removes the whole label, got \(e.texts) \(e.status)")
    check(e.areas[0].undoManager?.canUndo == true, "the deletion can be undone")
    e.areas[0].undoManager?.undo()
    check(e.areas[0].text == shown && e.status == "Saved", "undo brings the label back, got \(e.texts) \(e.status)")
    e.save(answer: "{\"ok\":true,\"revision\":\"v2\"}")
    check(e.saves.last?.markdown == "Ask [@Ana](/person/2) now", "as its link, got \(String(describing: e.saves.last))")
    e.focus(0, cursor: 0)
    e.areas[0].selectedRange = NSRange(location: label.location + 1, length: 2)
    if e.areas[0].delegate?.textView?(e.areas[0], shouldChangeTextIn: e.areas[0].selectedRange, replacementText: "Bo") == true { e.areas[0].insertText("Bo") }
    e.save(answer: "{\"ok\":true,\"revision\":\"v3\"}")
    check(e.saves.last?.markdown == "Ask Bo now", "typing over part of a label replaces it, got \(String(describing: e.saves.last))")

    // The editor shows the page behind it, and its toolbar has the app's tint.
    check(e.identified("gofastr.blockeditor.root")[0].backgroundColor == .clear, "no background of its own")
    e.window.tintColor = .purple
    e.window.tintAdjustmentMode = .normal
    e.window.endEditing(true)
    e.settle()
    e.focus(0, cursor: 0)
    let toolbar = e.areas[0].inputAccessoryView!
    let insert = e.all(toolbar).first { $0.accessibilityIdentifier == "gofastr.blockeditor.tool.plus" } as? UIButton
    let done = e.all(toolbar).first { $0.accessibilityIdentifier == "gofastr.blockeditor.tool.done" } as? UIButton
    check(insert?.tintColor == .purple, "the insert icon has the editor's tint, got \(String(describing: insert?.tintColor))")
    check(done?.titleColor(for: .normal) == .purple, "the Done label has the editor's tint, got \(String(describing: done?.titleColor(for: .normal)))")
    e.open("heading", "# One")
    e.focus(0, cursor: 0)
    let heading = e.all(e.areas[0].inputAccessoryView!).first { $0.accessibilityIdentifier == "gofastr.blockeditor.tool.heading" } as? UIButton
    check(heading?.backgroundColor == UIColor.purple.withAlphaComponent(0.14), "the current block's button has the editor's tint, got \(String(describing: heading?.backgroundColor))")

    // A focused to-do checked elsewhere keeps the cursor.
    e.open("todo", "- [ ] One\n- [ ] Two")
    e.focus(1, cursor: 2)
    e.show("- [ ] One\n- [x] Two", revision: "v2", id: "todo")
    let boxes = e.identified("gofastr.blockeditor.checkbox").map { $0.accessibilityLabel ?? "" }
    check(boxes == ["Incomplete checklist item", "Completed checklist item"], "checkbox states, got \(boxes)")
    check(e.focused == 1 && e.areas[1].selectedRange == NSRange(location: 2, length: 0), "the to-do keeps the cursor")

    // Numbers follow an insertion, a removal and a break in the list.
    func numbers() -> [String] {
        e.all(e.views).compactMap { ($0 as? UILabel)?.text }.filter { $0.range(of: "^[0-9]+\\.$", options: .regularExpression) != nil }
    }
    e.open("numbers", "1. a\n2. b\n3. c")
    e.focus(2, cursor: 1)
    e.show("1. a\n2. new\n3. b\n4. c", revision: "v2", id: "numbers")
    check(numbers() == ["1.", "2.", "3.", "4."] && e.focused == 3, "numbers after an insertion, got \(numbers())")
    e.show("1. b\n2. c", revision: "v3", id: "numbers")
    check(numbers() == ["1.", "2."] && e.focused == 1, "numbers after a removal, got \(numbers())")
    e.show("1. b\n\nbreak\n\n1. c", revision: "v4", id: "numbers")
    check(numbers() == ["1.", "1."] && e.focused == 2, "numbers after a break, got \(numbers())")

    // The new row takes focus while the one it replaces is still in the window,
    // so the keyboard has no reason to leave.
    e.open("keyboard", "One\n\nTwo\n\nThree")
    e.focus(1, cursor: 2)
    let stale = e.areas[1]
    var began: [Bool] = []
    let watch = NotificationCenter.default.addObserver(forName: UITextView.textDidBeginEditingNotification, object: nil, queue: nil) { _ in began.append(stale.window != nil) }
    e.show("One\n\nTwo more\n\nThree", revision: "v2", id: "keyboard")
    NotificationCenter.default.removeObserver(watch)
    check(began == [true] && stale.window == nil && !stale.isFirstResponder, "focus moves before the old row leaves, got \(began)")
    e.areas[1].insertText("!")
    check(e.texts == ["One", "Tw!o more", "Three"], "typing goes to the new row, got \(e.texts)")

    // Rows match the text after any mix of insertions, removals and moves.
    var seed: UInt64 = 7
    func random(_ below: Int) -> Int {
        seed = seed &* 6364136223846793005 &+ 1442695040888963407
        return Int((seed >> 33) % UInt64(below))
    }
    e.open("mix", "Start")
    for round in 0..<150 {
        let lines = (0..<(1 + random(7))).map { _ in ["a", "b", "c", "---", "- [ ] t", "- [x] t", "# h", "1. n"][random(8)] }
        e.show(lines.joined(separator: "\n\n"), revision: "m\(round)", id: "mix")
        let want = lines.filter { $0 != "---" }.map { $0.components(separatedBy: " ").last! }
        // An empty paragraph can stand in for one that was removed while it had the focus.
        guard e.texts.filter({ !$0.isEmpty }) == want else {
            check(false, "round \(round): \(lines) shows \(e.texts)")
            break
        }
        if !e.areas.isEmpty { e.focus(random(e.areas.count), cursor: random(2)) }
        e.save(answer: "{\"ok\":true}")
        guard GofastrBlockMarkdown.render(GofastrBlockMarkdown.parse(lines.joined(separator: "\n\n"))) == e.saves.last?.markdown else {
            check(false, "round \(round): \(lines) saves \(String(describing: e.saves.last))")
            break
        }
    }

    // An open block menu or suggestion sheet stays open, and newer text shows
    // when it closes.
    let pages: [String: Any] = [
        "triggers": [["prefix": "[[", "presentation": "sheet", "items": [["id": "p1", "label": "Plan", "insertText": "[[p1]]"]]]],
        "toolbarActions": [["id": "link", "label": "Link", "triggerPrefix": "[["]]
    ]
    let page = e.window.rootViewController!
    for (id, button) in [("menu", "gofastr.blockeditor.add_block"), ("sheet", "gofastr.blockeditor.action.link")] {
        e.open(id, "One\n\nTwo", extra: pages)
        e.focus(1, cursor: 1)
        e.tap(button)
        e.wait("\(id) must open") { page.presentedViewController?.viewIfLoaded?.window != nil && page.transitionCoordinator == nil }
        let menu = page.presentedViewController
        e.show(below, revision: "v2", id: id, extra: pages)
        e.settle()
        check(page.presentedViewController === menu && menu?.isBeingDismissed == false, "\(id) stays open")
        check(e.texts == ["One", "Two"] && e.status == newer, "\(id) holds the newer text, got \(e.texts) \(e.status)")
        menu?.dismiss(animated: false)
        e.wait("\(id) shows the newer text once closed, got \(e.texts)") { page.presentedViewController == nil && e.texts == ["Zero", "One", "Two"] }
        e.settle()
        check(e.focused == 2, "\(id) returns focus to its block, got \(String(describing: e.focused))")
    }

    // Someone reading further down stays there, whether or not the row changed.
    let lines = (1...80).map { "Line \($0)" }
    e.open("scroll", lines.joined(separator: "\n\n"))
    let scroll = UIScrollView(frame: CGRect(x: 0, y: 0, width: 390, height: 500))
    e.window.rootViewController!.view.addSubview(scroll)
    scroll.addSubview(e.views)
    let height = e.views.systemLayoutSizeFitting(CGSize(width: 390, height: 0), withHorizontalFittingPriority: .required, verticalFittingPriority: .fittingSizeLevel).height
    e.views.frame = CGRect(x: 0, y: 0, width: 390, height: height)
    scroll.contentSize = e.views.frame.size
    e.window.layoutIfNeeded()
    e.focus(1, cursor: 1)
    e.settle(0.3)
    scroll.contentOffset = CGPoint(x: 0, y: 1500)
    e.settle(0.3)
    check(scroll.contentOffset.y == 1500, "the view must scroll before the update, got \(scroll.contentOffset)")
    e.show((lines + ["Last"]).joined(separator: "\n\n"), revision: "v2", id: "scroll")
    e.settle(0.3)
    check(scroll.contentOffset.y == 1500 && e.focused == 1, "a new last block must not scroll, got \(scroll.contentOffset)")
    e.show(([lines[0], "Line two"] + lines[2...]).joined(separator: "\n\n"), revision: "v3", id: "scroll")
    e.settle(0.3)
    check(scroll.contentOffset.y == 1500 && e.focused == 1, "a change in the focused block must not scroll, got \(scroll.contentOffset)")

    // A notice above the editor changes nothing in the editor itself.
    func notice() {
        e.views.frame.origin.y += 120
        scroll.contentSize.height += 120
        e.settle(0.3)
    }
    func caret() -> CGRect { e.areas[e.focused ?? 0].convert(e.areas[e.focused ?? 0].caretRect(for: e.areas[e.focused ?? 0].selectedTextRange!.end), to: scroll) }
    notice()
    check(scroll.contentOffset.y == 1500, "a notice must not scroll someone reading elsewhere, got \(scroll.contentOffset)")
    for clipped in [false, true] {
        e.focus(20, cursor: 2)
        e.settle(0.3)
        scroll.contentOffset = CGPoint(x: 0, y: (clipped ? caret().midY : caret().maxY + 4) - 500)
        e.settle(0.3)
        notice()
        check(scroll.bounds.contains(CGPoint(x: caret().midX, y: caret().minY)) && scroll.bounds.contains(CGPoint(x: caret().midX, y: caret().maxY - 1)),
              "a notice must keep the typed line in view, got \(caret()) in \(scroll.bounds), clipped \(clipped)")
    }
    print("PASS: typing across revisions")
}
`
	runBlockEditorCatalyst(t, program, "PASS: typing across revisions")
}

func runBlockEditorCatalyst(t *testing.T, program, want string) {
	t.Helper()
	if testing.Short() {
		t.Skip("slow: compiles the UIKit renderer")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit checks require macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Xcode unavailable")
	}
	spec, err := swiftcheck.MacCatalystSpec(t, swiftcheck.SourcesFromFS(t, renderios.Sources))
	if err != nil {
		t.Skipf("macOS SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	contents := filepath.Join(dir, "BlockEditorChecks.app", "Contents")
	mustErr(t, os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700))
	const info = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.gofastr.blockeditor-checks</string>
<key>CFBundleExecutable</key><string>BlockEditorChecks</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`
	mustErr(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0o600))
	checks := filepath.Join(dir, "BlockEditorChecks.swift")
	mustErr(t, os.WriteFile(checks, []byte(blockEditorUIKitSupport+program), 0o600))
	executable := filepath.Join(contents, "MacOS", "BlockEditorChecks")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	pre, err := swiftcheck.Prepare(ctx, t, spec)
	mustErrf(t, err, "compile block editor UIKit check")
	mustErrf(t, pre.LinkExecutable(ctx, dir, executable, true, nil, "GofastrBlockEditor.swift", checks), "compile block editor UIKit check")
	run, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	output, err := exec.CommandContext(run, executable).CombinedOutput()
	mustErrIf(t, err != nil, "run block editor UIKit check: %v\n%s", err, output)
	mustErrIf(t, !strings.Contains(string(output), want), "unexpected output: %s", output)
}

func TestUIKitEditorSavesByItself(t *testing.T) {
	t.Parallel()
	const program = `
func runChecks(_ e: EditorDriver) {
    let auto: [String: Any] = ["autoSave": true]

    // One save follows a pause in typing.
    e.open("pause", "One", extra: auto)
    e.type(" a", in: 0)
    e.settle(0.3)
    e.areas[0].insertText("b")
    check(e.saves.isEmpty && e.status == "Unsaved changes", "nothing is saved while typing, got \(e.saves) \(e.status)")
    e.wait("a pause must save") { e.status == "Saved" }
    check(e.saves.count == 1 && e.saves[0].markdown == "One ab" && e.saves[0].revision == "v1", "one save carries the text, got \(e.saves)")
    check(e.focused == 0 && e.areas[0].text == "One ab", "typing goes on in the same block, got \(e.texts)")
    e.settle(1.3)
    check(e.saves.count == 1, "saved text is not saved again, got \(e.saves)")

    // Going to the background does not wait for the pause.
    e.areas[0].insertText("c")
    NotificationCenter.default.post(name: UIScene.didEnterBackgroundNotification, object: e.window.windowScene)
    e.wait("the background must save") { e.saves.count == 2 && e.status == "Saved" }
    check(e.saves.last?.markdown == "One abc", "the last letter is saved, got \(String(describing: e.saves.last))")

    // Another document takes the editor over.
    e.type("d", in: 0)
    e.show("Other", revision: "v1", id: "next", extra: auto)
    e.wait("unsaved text must be handed over") { e.leaves.count == 1 }
    check(e.leaves.first?.markdown == "One abcd" && e.texts == ["Other"], "the text goes to its own document, got \(e.leaves) \(e.texts)")

    // The editor closes.
    e.type(" x", in: 0)
    e.views.reconcile([])
    e.wait("closing must hand over the text") { e.leaves.count == 2 }
    check(e.leaves.last?.markdown == "Other x" && e.leaves.last?.revision == "v1", "closing saves, got \(String(describing: e.leaves.last))")
    e.settle(1.3)
    check(e.saves.count == 2, "a closed editor starts no save, got \(e.saves)")

    // A draft opens as unsaved text and is saved.
    e.open("draft", "Saved text", extra: ["autoSave": true, "draft": ["title": "Kept title", "markdown": "Kept"]])
    check(e.texts == ["Kept"] && e.title.text == "Kept title" && e.status == "Unsaved changes", "a draft shows, got \(e.texts) \(e.status)")
    e.wait("a draft must be saved") { e.saves.last?.markdown == "Kept" && e.status == "Saved" }

    // Without AutoSave nothing is saved or handed over.
    e.open("manual", "One")
    e.type("x", in: 0)
    e.settle(1.3)
    e.views.reconcile([])
    e.settle(0.3)
    check(e.saves.count == 3 && e.leaves.count == 2, "only Save saves, got \(e.saves) \(e.leaves)")

    // A new save session cancels the save, so the same text is saved again.
    e.open("session", "One", extra: auto)
    e.type("x", in: 0)
    e.save(answer: "{\"ok\":true}", arriving: {
        e.show("One", revision: "v1", id: "session", extra: ["autoSave": true, "saveSession": "blk-revision0002"])
    })
    e.wait("the new session must save the text") { e.saves.count == 5 && e.status == "Saved" }
    check(e.saves.last?.session == "blk-revision0002" && e.saves.last?.markdown == "Onex", "got \(e.saves)")

    // Text typed during a save that fails is tried once.
    e.type("y", in: 0)
    e.save(answer: "{\"ok\":false}", arriving: { e.type("z", in: 0) })
    e.wait("the newer text must be tried") { e.saves.count == 7 && e.status == "Save failed" }
    e.settle(1.3)
    check(e.saves.count == 7 && e.saves.last?.markdown == "Onexyz", "the newer text is tried once, got \(e.saves)")

    // Text from before AutoSave was turned off is still saved. Later text waits for Save.
    let manual: [String: Any] = ["autoSave": false, "saveSession": "blk-revision0002"]
    e.type("w", in: 0)
    e.show("Onex", revision: "v1", id: "session", extra: manual)
    e.wait("the text it owes must be tried") { e.saves.count == 8 && e.status == "Save failed" }
    e.answer(with: "{\"ok\":true}")
    // The renderer skips a component that is the same as before.
    e.show("Onex", revision: "v1", id: "session", extra: manual.merging(["placeholder": "Again"]) { $1 })
    e.wait("the text it owes must be saved") { e.saves.count == 9 && e.status == "Saved" }
    check(e.saves.last?.markdown == "Onexyzw", "got \(String(describing: e.saves.last))")
    e.type("v", in: 0)
    e.settle(1.3)
    check(e.saves.count == 9 && e.status == "Unsaved changes", "nothing is saved while it is off, got \(e.saves) \(e.status)")

    // Turning it on again starts a new timer.
    e.show("Onexyzw", revision: "v1", id: "session", extra: manual.merging(auto) { $1 })
    e.wait("turning it on must save the text") { e.saves.count == 10 }

    // A failed save is tried again without a change or a refresh.
    e.open("offline", "One", extra: auto)
    e.type("x", in: 0)
    e.save(answer: "{\"ok\":false}")
    let tries = e.saves.count
    e.answer(with: "{\"ok\":true}")
    e.wait("the same text must be tried again") { e.saves.count == tries + 1 && e.status == "Saved" }
    check(e.saves.last?.markdown == "Onex", "the kept text is stored, got \(String(describing: e.saves.last))")

    // Text typed onto a draft wins over the draft when no handler got it.
    let drafted: [String: Any] = ["autoSave": true, "draft": ["title": "Shared", "markdown": "A draft"]]
    e.open("onto-draft", "Saved text", extra: drafted)
    e.type(" NEW", in: 0)
    e.answer(with: "{\"ok\":false,\"unhandled\":true}")
    let closed = e.leaves.count
    e.views.reconcile([])
    e.wait("closing must hand over the draft") { e.leaves.count == closed + 1 }
    e.settle(0.1)
    e.answer(with: "{\"ok\":true}")
    e.open("onto-draft", "Saved text", extra: drafted)
    check(e.texts == ["A draft NEW"], "the text typed onto the draft shows, got \(e.texts)")
    e.wait("and is saved") { e.saves.last?.markdown == "A draft NEW" && e.status == "Saved" }
    print("PASS: block editor saves by itself")
}
`
	runBlockEditorCatalyst(t, program, "PASS: block editor saves by itself")
}

func TestUIKitEditorHideSaveAndFlush(t *testing.T) {
	t.Parallel()
	const program = `
func runChecks(_ e: EditorDriver) {
    let embedded: [String: Any] = ["autoSave": false, "hideSaveButton": true]
    e.open("embedded", "", extra: embedded)
    let saveBtn = e.identified("gofastr.blockeditor.save").first
    check(saveBtn?.isHidden == true, "inline save button must stay hidden")

    var cleanFlush: Bool?
    e.views.flush { cleanFlush = $0 }
    e.wait("clean flush completes") { cleanFlush != nil }
    check(cleanFlush == true && e.saves.isEmpty, "clean flush must not trigger save")

    e.title.text = "Ship loading screen"
    e.title.delegate?.textViewDidChange?(e.title)
    e.type("Cover tab restore", in: 0)
    e.answer(with: "{\"ok\":true,\"revision\":\"v2\"}")
    var dirtyFlush: Bool?
    e.views.flush { dirtyFlush = $0 }
    e.wait("dirty flush saves") { dirtyFlush != nil }
    check(dirtyFlush == true && e.saves.count == 1, "dirty flush must save once, got \(e.saves.count)")
    check(e.saves[0].title == "Ship loading screen" && e.saves[0].markdown == "Cover tab restore", "saved \(e.saves[0])")

    // Typing during an in-flight save must be flushed before completion resolves.
    let gate = DispatchSemaphore(value: 0)
    let lock = NSLock()
    var replies = ["{\"ok\":true,\"revision\":\"v3\"}", "{\"ok\":true,\"revision\":\"v4\"}"]
    var chainedSaves: [String] = []
    let prevBridge = GofastrBlockEditorComponent.bridge
    GofastrBlockEditorComponent.bridge = IOSBlockEditorBridge(
        save: { _, rev, _, md in
            if rev == "v2" { gate.wait() }
            lock.lock()
            chainedSaves.append(md)
            let reply = replies.isEmpty ? "{\"ok\":true}" : replies.removeFirst()
            lock.unlock()
            return reply
        },
        leave: { _, _, _, _ in "{\"ok\":true}" },
        cancel: { _ in }
    )
    e.type("!", in: 0)
    var chainedFlush: Bool?
    e.views.flush { chainedFlush = $0 }
    e.settle(0.05)
    e.type("?", in: 0)
    gate.signal()
    e.wait("chained flush finishes after latest text") { chainedFlush != nil }
    lock.lock()
    let latestChained = chainedSaves.last
    lock.unlock()
    check(chainedFlush == true && latestChained == "Cover tab restore!?", "got \(String(describing: latestChained))")

    // Failed flush must return false.
    GofastrBlockEditorComponent.bridge = prevBridge
    e.answer(with: "{\"ok\":false}")
    e.type("x", in: 0)
    var failedFlush: Bool?
    e.views.flush { failedFlush = $0 }
    e.wait("failed flush completes") { failedFlush != nil }
    check(failedFlush == false, "failed flush must report false")
    print("PASS: block editor hideSaveButton and flush")
}
`
	runBlockEditorCatalyst(t, program, "PASS: block editor hideSaveButton and flush")
}

func TestUIKitEditorChromeOnFocus(t *testing.T) {
	t.Parallel()
	const program = `
func isEffectivelyHidden(_ view: UIView?) -> Bool {
    var cur = view
    while let v = cur {
        if v.isHidden { return true }
        cur = v.superview
    }
    return false
}

func runChecks(_ e: EditorDriver) {
    let md = "Paragraph text\n\n| A | B |\n|---|---|\n| 1 | 2 |"
    let opts: [String: Any] = ["autoSave": true, "hideSaveButton": true, "chromeOnFocus": true]
    e.open("doc-focus", md, extra: opts)

    let addBtn = e.identified("gofastr.blockeditor.add_block").first
    let tableAddRow = e.identified("gofastr.blockeditor.table.add_row").first
    check(isEffectivelyHidden(addBtn), "Add block must stay hidden while unfocused on non-empty doc")
    check(isEffectivelyHidden(tableAddRow), "Table action bar must stay hidden while unfocused")

    // Focusing a text block reveals Add block while keeping the table action bar hidden.
    e.focus(0, cursor: 0)
    e.settle(0.05)
    check(!isEffectivelyHidden(addBtn), "Add block must appear when editing a text block")
    check(isEffectivelyHidden(tableAddRow), "Table action bar must remain hidden when editing a non-table block")

    // Focusing a table cell reveals the table action bar.
    if let cell = e.identified("gofastr.blockeditor.table.cell.1.0").first as? UITextField {
        cell.becomeFirstResponder()
        e.settle(0.05)
        check(!isEffectivelyHidden(tableAddRow), "Table action bar must appear when editing a table cell")
        cell.resignFirstResponder()
        e.settle(0.05)
        check(isEffectivelyHidden(tableAddRow), "Table action bar must hide again after blur")
    } else {
        fatalError("missing table cell")
    }

    // Blurring hides Add block again on a non-empty doc.
    e.window.endEditing(true)
    e.settle(0.05)
    check(isEffectivelyHidden(addBtn), "Add block must hide again after blur")

    // Toggling chromeOnFocus on the same unchanged document updates existing table bars immediately.
    e.open("doc-focus", md, extra: ["autoSave": true, "hideSaveButton": true, "chromeOnFocus": false])
    check(!isEffectivelyHidden(e.identified("gofastr.blockeditor.table.add_row").first), "Disabling chromeOnFocus must reveal existing table action bar")
    e.open("doc-focus", md, extra: opts)
    check(isEffectivelyHidden(e.identified("gofastr.blockeditor.table.add_row").first), "Re-enabling chromeOnFocus must hide existing table action bar")

    // An empty document keeps Add block visible so users can start writing.
    e.open("doc-empty", "", extra: opts)
    let emptyAdd = e.identified("gofastr.blockeditor.add_block").first
    check(!isEffectivelyHidden(emptyAdd), "Empty document should still show Add block")

    print("PASS: block editor chromeOnFocus")
}
`
	runBlockEditorCatalyst(t, program, "PASS: block editor chromeOnFocus")
}
