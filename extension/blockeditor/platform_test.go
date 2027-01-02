//gofastr:test-reads render/android/

package blockeditor_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
)

func TestAndroidAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	if output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.blockeditor.BlockEditorCoreTest")...).CombinedOutput(); err != nil {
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
