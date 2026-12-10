class AndroidStatusBarFixture {
    private static final int OTHER = 0x4;

    public static void main(String[] args) {
        check(24, View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR, View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
        check(29, View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR, View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
        check(34, WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS, WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS);
    }

    private static void check(int api, int status, int navigation) {
        Build.VERSION.SDK_INT = api;
        Window window = new Window();
        Window secondWindow = new Window();
        boolean[] night = {false};
        StatusBar bar = new StatusBar(window, () -> night[0]);
        StatusBar otherBar = new StatusBar(secondWindow, () -> night[0]);
        expect(StatusBar.operations().equals(List.of("light-icons", "dark-icons", "reset")), "discovered operations");
        expect(window.flags() == OTHER && window.writes() == 0, "discovery wrote to the window");
        bar.themeChanged();
        otherBar.themeChanged();
        expect(window.flags() == (OTHER | status | (api >= 26 ? navigation : 0)), "light theme lost unrelated flags");

        // Another window property can change navigation appearance independently.
        window.flags(window.flags() | navigation);
        expect(bar.run("light-icons", true).equals("completed"), "light icons failed");
        expect(window.flags() == (OTHER | navigation), "light icons changed other flags");
        expect((secondWindow.flags() & status) != 0 && secondWindow.writes() == 1, "override leaked to a second window");

        expect(bar.run("reset", true).equals("completed"), "reset failed");
        expect(window.flags() == (OTHER | navigation | status), "reset lost the light theme or another flag");

        expect(bar.run("dark-icons", true).equals("completed"), "dark icons failed");
        night[0] = true;
        bar.themeChanged();
        expect(window.flags() == (OTHER | status | (api == 24 ? navigation : 0)), "theme change discarded the override or changed unrelated flags");
        bar.clearOverride();
        expect(window.flags() == (OTHER | (api == 24 ? navigation : 0)), "departure did not restore the current dark theme");

        int writes = window.writes();
        bar.clearOverride();
        expect(bar.run("dark-icons", false).equals("cancelled"), "stale action was admitted");
        expect(bar.run("reset", false).equals("cancelled"), "stale reset was admitted");
        expect(bar.run("hide", true).equals("unsupported"), "visibility was accepted");
        expect(window.writes() == writes, "stale or invalid action touched the window");
        if (api >= 30) expect(window.decor.writes == 0, "modern Android used legacy flags");
        else expect(window.controller.writes == 0, "legacy Android used the insets controller");
    }

    private static void expect(boolean condition, String message) {
        if (!condition) throw new AssertionError("API " + Build.VERSION.SDK_INT + ": " + message);
    }
}

class Build {
    static class VERSION { static int SDK_INT; }
}

class Window {
    final View decor = new View();
    final WindowInsetsController controller = new WindowInsetsController();
    View getDecorView() { return decor; }
    WindowInsetsController getInsetsController() { return controller; }
    int flags() { return Build.VERSION.SDK_INT >= 30 ? controller.flags : decor.flags; }
    int writes() { return controller.writes + decor.writes; }
    void flags(int value) {
        if (Build.VERSION.SDK_INT >= 30) controller.flags = value;
        else decor.flags = value;
    }
}

class View {
    static final int SYSTEM_UI_FLAG_LIGHT_STATUS_BAR = 0x2000, SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR = 0x10;
    int flags = 0x4, writes;
    int getSystemUiVisibility() { return flags; }
    void setSystemUiVisibility(int value) { flags = value; writes++; }
}

class WindowInsetsController {
    static final int APPEARANCE_LIGHT_STATUS_BARS = 8, APPEARANCE_LIGHT_NAVIGATION_BARS = 16;
    int flags = 0x4, writes;
    void setSystemBarsAppearance(int value, int mask) { flags = (flags & ~mask) | (value & mask); writes++; }
}
