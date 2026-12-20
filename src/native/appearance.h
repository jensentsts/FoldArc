#pragma once
#include "layout.h"
#include <QSvgRenderer>
#include <QtWidgets>

namespace foldarc {
struct Color {
    const char *name, *light, *dark;
};
static constexpr Color colors[] = {
    {"chrome", "#f4f7fb", "#202020"},    {"surface", "#ffffff", "#191919"},
    {"menu", "#ffffff", "#2b2b2b"},      {"line", "#cedae5", "#484848"},
    {"field", "#ffffff", "#2b2b2b"},     {"hover", "#e4ebf7", "#383838"},
    {"header", "#f4f7fb", "#232323"},    {"selected", "#dce9ff", "#414141"},
    {"rowHover", "#f2f5f9", "#2c2c2c"},  {"rowSelected", "#dce7f7", "#414141"},
    {"chosen", "#245ccd", "#a7caff"},    {"accent", "#2864d1", "#83bdff"},
    {"ink", "#1d2b42", "#f7f7f7"},       {"secondary", "#435674", "#c4d3e4"},
    {"muted", "#eaf0f6", "#303030"},     {"disabled", "#78889f", "#8291a4"},
    {"scroll", "#b3b3b3", "#767676"},    {"pair", "#e0e7f1", "#313131"},
    {"tabHover", "#ccdbef", "#434343"},  {"currentHover", "#bfd8ff", "#525252"},
    {"hero", "#e3edff", "#252525"},      {"heroTitle", "#103c34", "#ecfff7"},
    {"tile", "#d5f5ea", "#154637"},      {"box", "#007b62", "#75dfbb"},
    {"folderTile", "#e9e9ff", "#373758"}};
inline bool night;
inline QHash<QString, QColor> palette;
inline QHash<QString, QIcon> icons;
inline QByteArray resource(const QString &name) {
    QFile file(":/foldarc/" + name);
    if (!file.open(QIODevice::ReadOnly))
        qFatal("Missing desktop artwork");
    return file.readAll();
}
inline void setTheme(bool dark) {
    night = dark;
    icons.clear();
    QString css = QString::fromUtf8(resource("desktop.qss"));
    css.replace("@rowHeight", QString::number(layout::row - 2));
    for (auto token : colors) {
        const auto hex = dark ? token.dark : token.light;
        palette[token.name] = QColor(hex);
        css.replace(QString("@") + token.name, hex);
    }
    QPalette p = qApp->style()->standardPalette();
    p.setColor(QPalette::Window, palette["chrome"]);
    p.setColor(QPalette::Base, palette["surface"]);
    p.setColor(QPalette::Button, palette["field"]);
    p.setColor(QPalette::Highlight, palette["selected"]);
    p.setColor(QPalette::HighlightedText, palette["chosen"]);
    p.setColor(QPalette::PlaceholderText, palette["secondary"]);
    for (auto role : {QPalette::WindowText, QPalette::Text, QPalette::ButtonText}) {
        p.setColor(role, palette["ink"]);
        p.setColor(QPalette::Disabled, role, palette["disabled"]);
    }
    qApp->setPalette(p);
    qApp->setStyleSheet(css);
}
inline QIcon glyph(QString name, QString tone = "secondary", int size = 20) {
    const QString key = name + "." + tone + QString::number(size);
    if (icons.contains(key))
        return icons.value(key);
    static const auto art = QJsonDocument::fromJson(resource("icons.json")).object();
    auto body = (tone == "ink" && name == "folder") ? QString{} : art["colors"][name].toString();
    const auto path = art["paths"][name].toString(art["paths"]["file"].toString());
    if (body.isEmpty()) {
        const auto color = tone == "white" ? QString("#ffffff") : palette[tone].name();
        body =
            QString(
                R"(<path d="%1" stroke="%2" fill="none" stroke-width="1.75" stroke-linejoin="round" stroke-linecap="round"/>)")
                .arg(path, color);
    }
    QSvgRenderer svg(QString(R"(<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">%1</svg>)")
                         .arg(body)
                         .toUtf8());
    QPixmap pix(size * 2, size * 2);
    pix.fill(Qt::transparent);
    QPainter painter(&pix);
    svg.render(&painter);
    painter.end();
    pix.setDevicePixelRatio(2);
    QIcon result(pix);
    result.addPixmap(pix, QIcon::Selected);
    return icons.insert(key, result).value();
}
inline QString fileGlyph(QString kind) {
    if (kind == "drive" || kind == "volume")
        return "volumeArt";
    if (kind == "dir" || kind == "folder")
        return "folder";
    if (kind == "archive" || kind == "zip")
        return "zip";
    if (kind == "image" || kind == "picture")
        return "picture";
    if (kind == "system")
        return "systemRootArt";
    if (kind == "sheet" || kind == "slide" || kind == "text")
        return kind;
    return "file";
}
inline void bindIcon(QAction *a, QString icon, QString tone = "secondary") {
    a->setProperty("art", icon);
    a->setProperty("tone", tone);
    a->setIcon(glyph(icon, tone));
}
inline QToolButton *tool(QWidget *owner, QAction *action, int w, int h, int icon = 16) {
    auto *b = new QToolButton(owner);
    b->setDefaultAction(action);
    b->setFixedSize(w, h);
    b->setIconSize({icon, icon});
    b->setAccessibleName(action->text());
    return b;
}

// Segments are derived from the address that the session actually opened.
class Breadcrumbs final : public QWidget {
    struct Part {
        QString label, path;
        QRect bounds;
    };
    QVector<Part> parts;
    QString current;
    QLineEdit *edit;
    int first = 0;
    void mousePressEvent(QMouseEvent *e) override {
        if (e->button() != Qt::LeftButton)
            return;
        for (int i = first; i < parts.size(); ++i)
            if (parts[i].bounds.contains(e->pos())) {
                if (i + 1 == parts.size())
                    break;
                edit->setText(parts[i].path);
                emit edit->returnPressed();
                return;
            }
        if (first && e->position().x() < 54) {
            QMenu menu;
            for (int i = first - 1; i >= 0; --i) {
                const auto dest = parts[i].path;
                menu.addAction(glyph("folder"), dest, this, [this, dest] {
                    edit->setText(dest);
                    emit edit->returnPressed();
                });
            }
            menu.exec(mapToGlobal(QPoint(0, height())));
            return;
        }
        edit->setVisible(true);
        edit->setFocus();
        edit->selectAll();
    }
    void mouseMoveEvent(QMouseEvent *) override { update(); }
    void leaveEvent(QEvent *) override { update(); }
    void paintEvent(QPaintEvent *) override {
        QPainter painter(this);
        const auto cursor = mapFromGlobal(QCursor::pos());
        int available = width() - 28;
        first = parts.size();
        while (first > 0) {
            int w = fontMetrics().horizontalAdvance(parts[first - 1].label) + 30;
            if (first < parts.size() && available < w + (first > 1 ? 32 : 0))
                break;
            --first;
            available -= w;
        }
        glyph(parts.size() == 1 ? "volumeArt" : "folder").paint(&painter, 4, (height() - 16) / 2, 16, 16);
        int left = 25;
        if (first) {
            glyph("more").paint(&painter, 26, (height() - 16) / 2, 16, 16);
            left += 26;
        }
        for (int i = first; i < parts.size(); ++i) {
            if (i > first || first) {
                glyph("right").paint(&painter, left, (height() - 12) / 2, 12, 12);
                left += 16;
            }
            auto &part = parts[i];
            auto fm = fontMetrics();
            part.bounds = QRect(left, 3, qMax(0, qMin(width() - left, fm.horizontalAdvance(part.label) + 12)),
                                height() - 6);
            if (underMouse() && part.bounds.contains(cursor)) {
                painter.setPen(Qt::NoPen);
                painter.setBrush(foldarc::palette["hover"]);
                painter.drawRoundedRect(part.bounds, 4, 4);
            }
            painter.setPen(foldarc::palette[i + 1 == parts.size() ? "chosen" : "secondary"]);
            painter.drawText(part.bounds, Qt::AlignCenter,
                             fm.elidedText(part.label, Qt::ElideMiddle, qMax(0, part.bounds.width() - 10)));
            left += part.bounds.width() + 2;
        }
    }

  public:
    explicit Breadcrumbs(QLineEdit *editor) : edit(editor) { setMouseTracking(true); }
    void setLocation(QString path) {
        if (current == path)
            return;
        current = path;
        parts.clear();
        if (path.isEmpty())
            return;
        parts.append({"/", "/", {}});
        QString dest;
        for (auto &label : path.split('/', Qt::SkipEmptyParts)) {
            dest += "/" + label;
            parts.append({label, dest, {}});
        }
        setToolTip(path);
        update();
    }
    bool available() const { return !parts.isEmpty(); }
};
// A single field owns its border, edit focus, separator and trailing action.
class Field final : public QFrame {
    QLineEdit *edit;
    QAction *trailing;
    bool location;
    Breadcrumbs *crumbs = nullptr;
    QString original;
    void switchMode(bool focus) {
        if (!crumbs)
            return;
        auto show = !focus && crumbs->available();
        crumbs->setVisible(show);
        edit->setVisible(!show);
    }
    void sync() {
        bool focus = edit->hasFocus();
        switchMode(focus);
        setProperty("focus", focus);
        style()->unpolish(this);
        style()->polish(this);
        update();
        if (location) {
            trailing->setText(focus ? "转到" : "复制路径");
            bindIcon(trailing, focus ? "right" : "copy");
        }
    }

  public:
    Field(QLineEdit *input, bool address)
        : edit(input), trailing(new QAction("搜索", this)), location(address) {
        setObjectName("field");
        auto *layout = new QHBoxLayout(this);
        layout->setContentsMargins(7, 1, 3, 1);
        layout->setSpacing(3);
        setFixedHeight(layout::field);
        setMinimumWidth(126);
        setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        edit->setMinimumWidth(44);
        if (location) {
            crumbs = new Breadcrumbs(edit);
            layout->addWidget(crumbs, 1);
        }
        layout->addWidget(edit, 1);
        edit->installEventFilter(this);
        auto *line = new QFrame(this);
        line->setObjectName("divider");
        line->setFixedSize(1, 16);
        layout->addWidget(line);
        bindIcon(trailing, "search");
        auto *button = tool(this, trailing, 27, 28);
        button->setFocusPolicy(Qt::NoFocus);
        layout->addWidget(button);
        connect(trailing, &QAction::triggered, this, [this] {
            if (location && !edit->hasFocus())
                QApplication::clipboard()->setText(edit->text());
            else
                emit edit->returnPressed();
        });
        sync();
    }
    void setAddress(QString text, QString directory) {
        original = text;
        if (!edit->hasFocus())
            edit->setText(text);
        crumbs->setLocation(directory);
        switchMode(edit->hasFocus());
    }
    void beginEditing() {
        edit->setVisible(true);
        edit->setFocus();
        edit->selectAll();
    }
    bool eventFilter(QObject *o, QEvent *e) override {
        if (o == edit && location && e->type() == QEvent::KeyPress &&
            static_cast<QKeyEvent *>(e)->key() == Qt::Key_Escape) {
            edit->setText(original);
            edit->clearFocus();
            return true;
        }
        if (o == edit && location && e->type() == QEvent::FocusOut)
            edit->setText(original);
        if (o == edit && (e->type() == QEvent::FocusIn || e->type() == QEvent::FocusOut))
            sync();
        return QFrame::eventFilter(o, e);
    }
};
class DesktopStyle final : public QProxyStyle {
  public:
    int pixelMetric(PixelMetric metric, const QStyleOption *opt = nullptr,
                    const QWidget *widget = nullptr) const override {
        if (metric == PM_IndicatorWidth || metric == PM_IndicatorHeight)
            return layout::check;
        if (metric == PM_ToolBarItemMargin || metric == PM_ToolBarFrameWidth)
            return 0;
        return QProxyStyle::pixelMetric(metric, opt, widget);
    }
    void drawPrimitive(PrimitiveElement element, const QStyleOption *opt, QPainter *p,
                       const QWidget *widget = nullptr) const override {
        if (element != PE_IndicatorItemViewItemCheck)
            return QProxyStyle::drawPrimitive(element, opt, p, widget);
        if (!(opt->state & (State_On | State_MouseOver)))
            return;
        p->save();
        p->setRenderHint(QPainter::Antialiasing);
        bool on = opt->state & State_On;
        auto blue = QColor("#2864d1");
        p->setBrush(on ? blue : QColor(Qt::transparent));
        p->setPen(on ? blue : palette["secondary"]);
        QRect r = QStyle::alignedRect(Qt::LeftToRight, Qt::AlignCenter, {16, 16}, opt->rect);
        p->drawRoundedRect(r, 4, 4);
        if (on)
            glyph("check", "white").paint(p, r.adjusted(1, 1, -1, -1));
        p->restore();
    }
};
class DirectoryArt final : public QFileIconProvider {
    const QIcon volume = glyph("volumeArt"), folder = glyph("folder");
    QIcon icon(const QFileInfo &fi) const override { return fi.isRoot() ? volume : folder; }
};
class HomeCard final : public QAbstractButton {
  public:
    enum Kind { Open, New, Manager };
    explicit HomeCard(Kind k) : kind(k) {
        setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
        setCursor(Qt::PointingHandCursor);
        setAccessibleName(k == Open ? "打开文件" : k == New ? "新建压缩包" : "文件管理器");
    }

  private:
    Kind kind;
    void paintEvent(QPaintEvent *) override {
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setRenderHint(QPainter::SmoothPixmapTransform);
        auto text = [&](int x, int y, int px, const QString &s, QColor color, bool bold = false) {
            auto f = font();
            f.setPixelSize(px);
            f.setBold(bold);
            p.setFont(f);
            p.setPen(color);
            p.drawText(x, y, s);
        };
        bool hero = kind == Open;
        p.setPen(underMouse() || (hasFocus() && window()->testAttribute(Qt::WA_KeyboardFocusChange))
                     ? QPen(paletteColor("accent"))
                 : hero ? QPen(Qt::NoPen)
                        : QPen(paletteColor("line")));
        p.setBrush(paletteColor(hero ? "hero" : "surface"));
        p.drawRoundedRect(rect().adjusted(1, 1, -1, -1), 16, 16);
        p.setPen(Qt::NoPen);
        if (hero) {
            const int y = height() / 2;
            text(40, y - 54, 13, "ZIP / 7Z / RAR / TAR / ZST / XZ", paletteColor("accent"));
            text(40, y - 4, 30, "把文件拖到这里", paletteColor("heroTitle"), true);
            p.setPen(Qt::NoPen);
            p.setBrush(isDown() ? QColor("#006abd") : QColor("#0078d4"));
            p.drawRoundedRect(40, y + 34, 137, 44, 9, 9);
            glyph("folder").paint(&p, 63, y + 46, 21, 21);
            text(91, y + 61, 15, "打开文件", Qt::white, true);
            static QPixmap mark(":/foldarc/mark.png");
            int size = qMin(200, height() - 36);
            p.drawPixmap(width() - size - 78, y - size / 2, size, size, mark);
        } else {
            p.setBrush(paletteColor(kind == New ? "tile" : "folderTile"));
            p.drawRoundedRect(26, 25, 72, 72, 11, 11);
            glyph(kind == New ? "box" : "folder", "box", 46).paint(&p, 39, 38, 46, 46);
            glyph("right").paint(&p, width() - 44, 52, 17, 17);
            text(26, height() - 59, 20, accessibleName(), paletteColor("ink"));
            text(26, height() - 28, 13, kind == New ? "ZIP · 7Z · TAR" : "浏览本地文件和压缩包",
                 paletteColor("secondary"));
        }
    }
    QColor paletteColor(const QString &s) const { return foldarc::palette.value(s); }
};
} // namespace foldarc
