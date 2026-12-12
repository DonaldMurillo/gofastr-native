import android.content.Context;
import android.graphics.Canvas;
import android.widget.Button;
import android.widget.LinearLayout;
import com.example.trailchart.TrailChartFactory;
import dev.gofastr.nativeui.Extensions;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.ArrayList;
import java.util.List;

public class ChartTest {
    static JSONObject point(String id, int value) {
        return new JSONObject().put("id", id).put("label", "Ride " + id).put("value", value);
    }

    static JSONObject series(JSONObject... points) {
        return new JSONObject().put("unit", "km").put("points", new JSONArray(points));
    }

    public static void main(String[] args) throws Exception {
        TrailChartFactory factory = new TrailChartFactory();
        assert "available".equals(factory.capabilities(Context::new).get("com.example.trailchart/v1"));
        List<String> events = new ArrayList<>();
        for (int cycle = 0; cycle < 30; cycle++) {
            Extensions.Component chart = factory.mount(Context::new, series(point("a", 5), point("b", 10)), events::add);
            LinearLayout view = (LinearLayout) chart.view();
            Button a = (Button) view.getChildAt(0);
            Button retired = (Button) view.getChildAt(1);
            assert a.text.equals("Ride a   5 km") && a.minHeight >= 48;
            Canvas canvas = new Canvas();
            a.draw(canvas);
            assert canvas.widths.equals(List.of(100f, 50f));
            chart.resume();
            a.performClick();
            chart.suspend();
            a.performClick();
            chart.update(series(point("a", 0)), key -> events.add("new-" + key));
            assert chart.view() == view && view.getChildCount() == 1 && view.getChildAt(0) == a;
            assert a.text.equals("Ride a   0 km");
            canvas.widths.clear();
            a.draw(canvas);
            assert canvas.widths.equals(List.of(100f, 0f));
            a.performClick();
            chart.resume();
            retired.performClick();
            a.performClick();
            chart.dispose();
            chart.resume();
            chart.update(series(point("b", 7)), events::add);
            a.performClick();
            assert view.getChildCount() == 0;
            assert events.equals(List.of("a", "new-a")) : events;
            events.clear();
        }
    }
}
