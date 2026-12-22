// FoldArc desktop. The host owns widgets and the OS event loop. Selection,
// history, search, paging, split groups and archive I/O live in the session.
#include <QtWidgets>
#include <cerrno>
#include <cstdio>
#include <optional>
#include <unistd.h>

#include "appearance.h"
#include "keyboard.h"
#include "caption.h"
#include "platform.h"
#include "reader.h"
#include "file_details.h"
#include "settings.h"
#include "tab_transfer.h"
using foldarc::bindIcon;
using foldarc::fileGlyph;
using foldarc::glyph;
#include <filesystem>
#include <system_error>

namespace {
namespace metrics = foldarc::layout;
constexpr int ActionWidth = metrics::menuWidth, ActionHeight = metrics::menuHeight;
QStringList strings(const QJsonValue &value) {
    QStringList result;
    for (auto item : value.toArray())
        if (item.isString())
            result << item.toString();
    return result;
}
class OutputButton final : public QToolButton {
    QPoint start;

  public:
    QStringList files;
    void mousePressEvent(QMouseEvent *e) override {
        start = e->pos();
        QToolButton::mousePressEvent(e);
    }
    void mouseMoveEvent(QMouseEvent *e) override {
        if (!isDown() || files.isEmpty() ||
            (e->pos() - start).manhattanLength() < QApplication::startDragDistance())
            return QToolButton::mouseMoveEvent(e);
        setDown(false);
        QList<QUrl> urls;
        for (const auto &file : files)
            urls << QUrl::fromLocalFile(file);
        QDrag drag(this);
        auto *mime = new QMimeData;
        mime->setUrls(urls);
        drag.setMimeData(mime);
        drag.setPixmap(icon().pixmap(32, 32));
        drag.exec(Qt::CopyAction);
    }
};
// Copy in a worker. A move never falls back to deleting the original after
// an unsuccessful cross-device rename. Do not follow directory symlinks.
QString transfer(const QStringList &files, const QString &to, bool move) {
    namespace fs = std::filesystem;
    for (const auto &src : files) {
        QFileInfo file(src);
        QDir dir(to);
        const auto dest = dir.filePath(file.fileName());
        if (file.fileName().isEmpty() || !file.exists() || QFileInfo::exists(dest) ||
            QFileInfo(dest).isSymLink())
            return "文件不存在或目标已存在：" + src;
        const auto origin = file.canonicalFilePath();
        const auto folder = dir.canonicalPath();
        if (folder.isEmpty() || origin.isEmpty() ||
            (file.isDir() && (origin == folder || folder.startsWith(origin + "/"))))
            return "目标目录不可用或位于源目录内";
        auto source = fs::path(QFile::encodeName(src).constData());
        auto target = fs::path(QFile::encodeName(dest).constData());
        std::error_code ec;
        if (move) {
            if (!QDir().rename(src, dest))
                return "无法移动：" + src;
        } else {
            fs::copy(source, target, fs::copy_options::recursive | fs::copy_options::copy_symlinks, ec);
            if (ec)
                return src + "\n" + QString::fromStdString(ec.message());
        }
    }
    return {};
}
} // namespace

using Frame = QJsonObject;

static QString droppedFolder(const QMimeData *data) {
    const auto urls = data->urls();
    if (urls.size() != 1 || !urls.first().isLocalFile())
        return {};
    const auto path = urls.first().toLocalFile();
    return QFileInfo(path).isDir() ? path : QString();
}

class FolderTabs final : public QTabBar {
  public:
    std::function<void(QString)> openFolder;
    std::function<void(int)> startMove;
    std::function<void(QByteArray, int)> acceptTab;
    int pressed = -1;
    QPoint origin;
    void mousePressEvent(QMouseEvent *e) override {
        origin = e->pos();
        pressed = e->button() == Qt::LeftButton ? tabAt(origin) : -1;
        QTabBar::mousePressEvent(e);
    }
    void mouseMoveEvent(QMouseEvent *e) override {
        if (pressed >= 0 && (e->buttons() & Qt::LeftButton) &&
            (origin - e->pos()).manhattanLength() >= QApplication::startDragDistance()) {
            int i = std::exchange(pressed, -1);
            if (i < count())
                startMove(i);
            return;
        }
        QTabBar::mouseMoveEvent(e);
    }
    void mouseReleaseEvent(QMouseEvent *e) override {
        pressed = -1;
        QTabBar::mouseReleaseEvent(e);
    }
    QSize tabSizeHint(int) const override { return {metrics::tabWidth, metrics::caption}; }
    QSize minimumTabSizeHint(int) const override {
        return {metrics::icon + metrics::close + metrics::gutter, metrics::caption};
    }
    void tabLayoutChange() override {
        QTabBar::tabLayoutChange();
        for (int i = 0; i < count(); ++i)
            if (auto *button = tabButton(i, RightSide)) {
                const auto r = tabRect(i);
                button->move(r.right() + 1 - button->width() - 2, (height() - button->height()) / 2);
            }
    }
    void insertPage() {
        int i = addTab("");
        auto *button = new QToolButton;
        button->setFixedSize(metrics::close, metrics::close);
        button->setObjectName("tabClose");
        button->setToolTip("关闭标签页");
        connect(button, &QToolButton::clicked, this, [this, button] {
            for (int j = 0; j < count(); ++j)
                if (tabButton(j, RightSide) == button) {
                    emit tabCloseRequested(j);
                    break;
                }
        });
        setTabButton(i, RightSide, button);
    }
    void refreshArt() {
        for (int i = 0; i < count(); ++i) {
            auto tab = tabData(i).toJsonObject();
            QString icon = tab["LocationGrid"].toBool() || tab["Path"].toString().isEmpty()
                               ? "systemRootArt"
                               : (tab["Volume"].toBool() || tab["Icon"] == "drive" ? "volumeArt" : "folder");
            setTabIcon(i, glyph(icon));
            auto *b = static_cast<QToolButton *>(tabButton(i, RightSide));
            b->setIcon(glyph("close"));
            b->setIconSize({13, 13});
            b->setVisible(count() > 1);
        }
        update();
    }
    void paintEvent(QPaintEvent *) override {
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(Qt::NoPen);
        auto &colors = foldarc::palette;
        const auto cursor = mapFromGlobal(QCursor::pos());
        for (int i = 0; i < count(); ++i) {
            auto rect = tabRect(i).adjusted(2, 2, -2, -2);
            const int part = tabData(i).toJsonObject()["Part"].toInt();
            const bool current = i == currentIndex(), hover = underMouse() && rect.contains(cursor);
            p.setPen(Qt::NoPen);
            if (part == 1 && i + 1 < count()) {
                p.setBrush(colors["pair"]);
                p.drawRoundedRect(rect.united(tabRect(i + 1).adjusted(2, 2, -2, -2)), 6, 6);
            }
            if (current || hover) {
                p.setBrush(colors[current ? (hover ? "currentHover" : "selected") : "tabHover"]);
                p.drawRoundedRect(rect, 6, 6);
            }
            if (part == 2)
                p.fillRect(rect.x() - 2, 10, 1, 16, colors["joinMark"]);
            const int room = rect.width() - (count() > 1 ? metrics::close : 0);
            const int inset = qBound(0, (room - metrics::icon) / 2, metrics::tabInset);
            int x = rect.left() + inset;
            tabIcon(i).paint(&p, x, (height() - metrics::icon) / 2, metrics::icon, metrics::icon);
            x += metrics::icon + metrics::tabGap;
            QRect label(x, 0, qMax(0, rect.left() + room - x), height());
            auto text = fontMetrics().elidedText(tabText(i), Qt::ElideRight, label.width());
            if (text != QString(QChar(0x2026))) {
                p.setPen(colors[current ? "chosen" : "secondary"]);
                p.drawText(label, Qt::AlignLeft | Qt::AlignVCenter, text);
            }
            if (current)
                p.fillRect(rect.x() + 3, height() - 4, rect.width() - 6, 3, colors["accent"]);
        }
    }
    FolderTabs() {
        setAcceptDrops(true);
        setMouseTracking(true);
        setIconSize({16, 16});
        setFixedHeight(metrics::caption);
        setExpanding(false);
        setUsesScrollButtons(false);
        setElideMode(Qt::ElideMiddle);
        setMovable(false);
        setDocumentMode(true);
        setContextMenuPolicy(Qt::CustomContextMenu);
    }
    void dragEnterEvent(QDragEnterEvent *e) override {
        if (e->mimeData()->hasFormat(foldarc::TabTransfer::format)) {
            e->acceptProposedAction();
            return;
        }
        if (e->mimeData()->urls().size() == 1 && e->mimeData()->urls().first().isLocalFile()) {
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
    void dropEvent(QDropEvent *e) override {
        if (e->mimeData()->hasFormat(foldarc::TabTransfer::format)) {
            int i = tabAt(e->position().toPoint());
            int slot = i < 0 ? count() : i + (e->position().x() > tabRect(i).center().x());
            acceptTab(e->mimeData()->data(foldarc::TabTransfer::format), slot);
            e->acceptProposedAction();
            return;
        }
        const auto folder = droppedFolder(e->mimeData());
        if (!folder.isEmpty()) {
            openFolder(folder);
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
};

class ListHeader final : public QHeaderView {
    QRect checkbox() const {
        return {sectionViewportPosition(0) + 8, (height() - metrics::check) / 2, metrics::check,
                metrics::check};
    }
    void paintSection(QPainter *p, const QRect &bounds, int section) const override {
        p->save();
        QHeaderView::paintSection(p, bounds, section);
        p->restore();
        if (section != 0)
            return;
        auto rect = checkbox();
        p->save();
        p->setRenderHint(QPainter::Antialiasing);
        p->setPen(QPen(foldarc::palette["secondary"], 1));
        p->setBrush(state == Qt::Unchecked ? QColor(Qt::transparent) : QColor("#2864d1"));
        p->drawRoundedRect(rect.adjusted(1, 1, -1, -1), 4, 4);
        if (state == Qt::Checked)
            glyph("check", "white").paint(p, rect.adjusted(3, 3, -3, -3));
        if (state == Qt::PartiallyChecked) {
            p->setPen(QPen(Qt::white, 2));
            p->drawLine(rect.center() - QPoint(4, 0), rect.center() + QPoint(4, 0));
        }
        p->restore();
    }
    void mousePressEvent(QMouseEvent *e) override {
        if (e->button() == Qt::LeftButton && checkbox().adjusted(-5, -5, 5, 5).contains(e->pos())) {
            if (toggle)
                toggle(state != Qt::Checked);
            return;
        }
        QHeaderView::mousePressEvent(e);
    }

  public:
    Qt::CheckState state = Qt::Unchecked;
    std::function<void(bool)> toggle;
    ListHeader() : QHeaderView(Qt::Horizontal) {}
};
class Listing final : public QTreeWidget {
  public:
    std::function<void(Frame, bool)> pick;
    std::function<void()> focusParent;
    void mousePressEvent(QMouseEvent *e) override {
        auto *item = itemAt(e->pos());
        if (item && !parentRow(row(item)) && e->button() == Qt::LeftButton) {
            QStyleOptionViewItem option;
            initViewItemOption(&option);
            option.rect = visualItemRect(item);
            option.features |= QStyleOptionViewItem::HasCheckIndicator;
            auto box = style()->subElementRect(QStyle::SE_ItemViewItemCheckIndicator, &option, this);
            if (box.adjusted(-3, -3, 3, 3).contains(e->pos())) {
                pick(row(item), true);
                e->accept();
                return;
            }
        }
        QTreeWidget::mousePressEvent(e);
    }
    void keyPressEvent(QKeyEvent *e) override {
        if (e->key() == Qt::Key_Space && e->modifiers() == Qt::ControlModifier && currentItem()) {
            if (!parentRow(row(currentItem())))
                pick(row(currentItem()), true);
            return;
        }
        const auto before = currentItem();
        auto *up = topLevelItem(0);
        if (up && parentRow(row(up)) && !e->modifiers()) {
            if (e->key() == Qt::Key_Home && topLevelItemCount() > 1) {
                auto *first = topLevelItem(1);
                setCurrentItem(first);
                scrollToItem(first);
                pick(row(first), false);
                return;
            }
            if (e->key() == Qt::Key_Up && indexOfTopLevelItem(before) <= 1) {
                clearSelection();
                setCurrentItem(up, 0, QItemSelectionModel::NoUpdate);
                scrollToItem(up);
                if (focusParent)
                    focusParent();
                return;
            }
            if (before == up && (e->key() == Qt::Key_Enter || e->key() == Qt::Key_Return)) {
                emit itemActivated(up, 0);
                return;
            }
        }
        QTreeWidget::keyPressEvent(e);
        if (before != currentItem() && currentItem() && !Listing::parentRow(row(currentItem())) &&
            !(e->modifiers() & Qt::ControlModifier))
            pick(row(currentItem()), false);
    }
    ListHeader *columns = new ListHeader;
    Listing() {
        setHeader(columns);
        setRootIsDecorated(false);
        setObjectName("entries");
        setIconSize(QSize(18, 18));
        header()->setFixedHeight(metrics::header);
        header()->setStretchLastSection(false);
        header()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
        setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
        setUniformRowHeights(true);
        setSelectionMode(ExtendedSelection);
        setHeaderLabels({"名称", "类型", "大小", "修改时间"});
        header()->setSectionResizeMode(0, QHeaderView::Stretch);
        header()->setSectionsClickable(true);
        setColumnWidth(1, metrics::type);
        setColumnWidth(2, metrics::bytes);
        setColumnWidth(3, metrics::modified);
        header()->setMinimumSectionSize(56);
        header()->setSortIndicatorShown(true);
        header()->setSortIndicator(0, Qt::AscendingOrder);
        setDragEnabled(true);
        setContextMenuPolicy(Qt::CustomContextMenu);
    }
    Frame row(QTreeWidgetItem *item) const {
        return item ? item->data(0, Qt::UserRole).toJsonObject() : Frame();
    }
    static int id(const Frame &r) { return r.value("ID").toInt(r.value("id").toInt()); }
    static QString name(const Frame &r) { return r.value("name").toString(r.value("Name").toString()); }
    static QString path(const Frame &r) { return r.value("path").toString(r.value("Path").toString()); }
    static bool folder(const Frame &r) {
        return r["Dir"].toBool() || r["icon"] == "folder" || r["icon"] == "drive";
    }
    void startDrag(Qt::DropActions) override {
        QList<QUrl> paths;
        for (auto *item : selectedItems()) {
            const auto p = path(row(item));
            if (QDir::isAbsolutePath(p))
                paths.append(QUrl::fromLocalFile(p));
        }
        if (paths.isEmpty())
            return;
        QDrag drag(this);
        auto *data = new QMimeData;
        data->setUrls(paths);
        drag.setMimeData(data);
        if (currentItem())
            drag.setPixmap(currentItem()->icon(0).pixmap(32, 32));
        drag.exec(Qt::CopyAction);
    }
    static bool parentRow(const Frame &r) { return r.value("parentRow").toBool(); }
    void populate(QJsonArray rows, QString key, bool canUp) {
        if (canUp)
            rows.prepend(Frame{{"parentRow", true}, {"name", "返回上一级目录"}, {"id", -1}});
        QSignalBlocker guard(this);
        const bool reuse = property("location").toString() == key && topLevelItemCount() == rows.size() &&
                           (rows.isEmpty() || parentRow(row(topLevelItem(0))) == canUp);
        int offset = verticalScrollBar()->value();
        bool sameWindow = property("location").toString() == key;
        auto focus = row(currentItem());
        setUpdatesEnabled(false);
        if (!reuse)
            clear();
        QTreeWidgetItem *first = nullptr;
        int i = 0;
        for (auto it : rows) {
            const auto r = it.toObject();
            auto *line = reuse ? topLevelItem(i) : new QTreeWidgetItem(this);
            ++i;
            if (parentRow(r)) {
                line->setData(0, Qt::UserRole, r);
                line->setFlags(Qt::ItemIsEnabled);
                if (sameWindow && parentRow(focus))
                    setCurrentItem(line, 0, QItemSelectionModel::NoUpdate);
                line->setText(0, name(r));
                line->setIcon(0, glyph("parentFolder"));
                line->setFirstColumnSpanned(true);
                continue;
            }
            auto date = r["date"].toString(r["Date"].toString());
            if (date.isEmpty() && r["mtime"].toInteger() > 0)
                date = QDateTime::fromSecsSinceEpoch(r["mtime"].toInteger()).toString("yyyy-MM-dd HH:mm");
            const QStringList values{name(r), r["type"].toString(r["Type"].toString()),
                                     r["size"].toString(r["Size"].toString()), date};
            for (int col = 0; col < values.size(); ++col)
                line->setText(col, values[col]);
            line->setFlags(line->flags() & ~Qt::ItemIsUserCheckable);
            line->setData(0, Qt::UserRole, r);
            line->setIcon(
                0, glyph(fileGlyph(r["icon"].toString(r["Icon"].toString(folder(r) ? "folder" : "file")))));
            line->setTextAlignment(2, Qt::AlignRight | Qt::AlignVCenter);
            bool selected = r["selected"].toBool() || r["Selected"].toBool() || r["Picked"].toBool();
            line->setCheckState(0, selected ? Qt::Checked : Qt::Unchecked);
            line->setSelected(selected);
            if (selected && !first)
                first = line;
            if (sameWindow && !focus.isEmpty() && id(focus) == id(r))
                setCurrentItem(line, 0, QItemSelectionModel::NoUpdate);
        }
        const int checked = selectedItems().size();
        columns->state = !checked
                             ? Qt::Unchecked
                             : (checked == rows.size() - int(canUp) ? Qt::Checked : Qt::PartiallyChecked);
        columns->viewport()->update();
        setUpdatesEnabled(true);
        setProperty("location", key);
        if (sameWindow)
            verticalScrollBar()->setValue(offset);
        else if (first) {
            setCurrentItem(first, 0, QItemSelectionModel::NoUpdate);
            scrollToItem(first, PositionAtCenter);
        }
    }
};

class Desktop final : public QMainWindow {
    QSocketNotifier input{STDIN_FILENO, QSocketNotifier::Read};
    QByteArray buffer;
    Frame view, panes;
    bool awaiting = false;
    QQueue<Frame> queue;
    FolderTabs *tabs = new FolderTabs;
    Listing *mainList = new Listing, *peer = new Listing;
    QSplitter *split = new QSplitter;
    foldarc::Field *addressField = nullptr;
    QLineEdit *path = new QLineEdit, *search = new QLineEdit;
    QStackedWidget *pages = new QStackedWidget;
    QTextBrowser *preview = new QTextBrowser;
    foldarc::Reader *reader = new foldarc::Reader(preview);
    QDockWidget *inspector = new QDockWidget("预览", this);
    QToolBar *caption = new foldarc::WindowCaption(this), *commands = addToolBar("操作"), *navigation = addToolBar("位置");
    QTimer poll, resizeDelay, factsPoll;
    foldarc::facts::Reader facts;
    QJsonArray currentFacts;
    QList<QAction *> propertiesActions;
    QLabel *title = new QLabel("叠卷   ·   FoldArc");
    QLabel *art = new QLabel, *detailsTitle = new QLabel, *detailsMeta = new QLabel;
    QAction *backAction, *nextAction, *upAction;
    QAction *theme, *cut, *copy, *renameFile, *pasteFiles, *deleteFiles;
    QLabel *page = new QLabel;
    QProgressBar *progress = new QProgressBar;
    QAction *lock, *pageItem, *save, *test, *extract, *compress, *add, *newTab, *divide, *previous, *next;
    int active = 0;
    void pump() {
        if (awaiting || queue.isEmpty())
            return;
        auto request = queue.dequeue();
        lastOp = request["op"].toString();
        auto line = QJsonDocument(request).toJson(QJsonDocument::Compact) + '\n';
        awaiting = true;
        if (fwrite(line.constData(), 1, line.size(), stdout) != size_t(line.size()) || fflush(stdout) != 0)
            qApp->exit(1);
    }
    void send(QString op, int id = 0, QString value = {}, QString password = {}, bool toggle = false) {
        auto keys = QApplication::keyboardModifiers();
        Frame data{{"op", op},
                   {"id", id},
                   {"value", value},
                   {"password", password},
                   {"multi", toggle || keys.testFlag(Qt::ControlModifier)},
                   {"range", !toggle && keys.testFlag(Qt::ShiftModifier)}};
        if (!queue.isEmpty() && queue.back()["op"] == op && (op == "paneResize" || op == "search"))
            queue.back() = data;
        else
            queue.enqueue(data);
        pump();
    }
    void sendPaths(QString op, const QStringList &paths) {
        queue.enqueue(Frame{{"op", op}, {"paths", QJsonArray::fromStringList(paths)}});
        pump();
    }
    void receive() {
        char bytes[32768];
        auto n = ::read(STDIN_FILENO, bytes, sizeof(bytes));
        if (n < 0 && errno == EINTR)
            return;
        if (n <= 0) {
            qApp->exit(1);
            return;
        }
        buffer.append(bytes, int(n));
        if (!buffer.endsWith('\n'))
            return;
        auto response = QJsonDocument::fromJson(buffer).object();
        buffer.clear();
        if (response.contains("releases")) {
            if (preferences)
                preferences->showHistory(response["releases"].toArray());
            awaiting = false;
            pump();
            return;
        }
        view = std::move(response);
        if (view.isEmpty()) {
            qApp->exit(1);
            return;
        }
        if (preferences)
            preferences->sync(view);
        apply();
        // The reader now owns one page. Release decoded wire payloads before
        // the next response, including an exported session once published.
        for (auto key : {"image", "rgba", "drawing", "reading"})
            view.remove(key);
        awaiting = false;
        afterTransfer();
        view.remove("wire");
        pump();
        finishMenu();
    }
    void open() {
        auto file = QFileDialog::getOpenFileName(this, "打开压缩包");
        if (!file.isEmpty())
            send("open", 0, file);
    }
    QPointer<foldarc::Settings> preferences;
    void settingsAction(QString id, QString operation) {
        if (operation == "pref" || operation == "releaseNotes") {
            send(operation, 0, id);
            return;
        }
        queue.enqueue(Frame{{"op", "pluginAction"}, {"value", id}, {"level", operation}});
        pump();
    }
    void settings() {
        foldarc::Settings panel(this, view["prefs"].toObject());
        preferences = &panel;
        panel.command = [this](QString id, QString action) { settingsAction(id, action); };
        send("plugins");
        panel.exec();
        preferences = nullptr;
        send("pluginsClosed");
    }
    void saveAs() {
        QDialog dialog(this);
        dialog.setWindowTitle("保存压缩包");
        QFormLayout form(&dialog);
        QComboBox level;
        for (auto choice : {qMakePair("均衡", "normal"), qMakePair("快速", "fast"),
                            qMakePair("高压缩", "max"), qMakePair("仅存储", "store")})
            level.addItem(choice.first, choice.second);
        QLineEdit password;
        password.setEchoMode(QLineEdit::Password);
        password.setPlaceholderText("可选 · ZIP 或 7Z");
        form.addRow("压缩级别", &level);
        form.addRow("密码", &password);
        QDialogButtonBox buttons(QDialogButtonBox::Save | QDialogButtonBox::Cancel);
        connect(&buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
        connect(&buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
        form.addRow(&buttons);
        if (!dialog.exec())
            return;
        QString filters = "ZIP (*.zip);;7Z (*.7z)";
        if (password.text().isEmpty())
            filters += ";;TAR (*.tar);;TAR.GZ (*.tar.gz)";
        QString choice;
        auto dest = QFileDialog::getSaveFileName(this, "保存压缩包", "Archive", filters, &choice);
        if (dest.isEmpty())
            return;
        if (QFileInfo(dest).suffix().isEmpty())
            dest += choice.section('*', 1).section(')', 0, 0);
        saveTo(dest, level.currentData().toString(), password.text());
    }
    void saveTo(const QString &dest, const QString &level, const QString &password) {
        queue.enqueue(Frame{{"op", "save"}, {"value", dest}, {"level", level}, {"password", password}});
        pump();
    }
    void applyTheme(bool dark) {
        foldarc::setTheme(dark);
        bindIcon(theme, dark ? "sun" : "moon", "ink");
        for (auto a : findChildren<QAction *>()) {
            auto icon = a->property("art").toString();
            if (!icon.isEmpty())
                bindIcon(a, icon, a->property("tone").toString());
        }
        tabs->refreshArt();
        update();
    }
    void updateFileActions() {
        bool local = view["localFolder"].toBool() && !view["busy"].toBool();
        auto files = strings(view["paths"]);
        for (auto a : {cut, copy, deleteFiles})
            a->setEnabled(local && !files.isEmpty());
        renameFile->setEnabled(local && files.size() == 1);
        const auto *clip = QApplication::clipboard()->mimeData();
        pasteFiles->setEnabled(local && !transferJob && clip && clip->hasUrls());
    }
    void createActions() {
        auto button = [](QToolBar *bar, QAction *a, QString icon, int width = 32, QString role = {}) {
            const bool caption = bar->objectName() == "caption";
            const bool nav = bar->objectName() == "navigation";
            bindIcon(a, icon, role == "primary" ? "white" : (caption ? "ink" : "secondary"));
            auto *b = static_cast<QToolButton *>(bar->widgetForAction(a));
            b->setObjectName(role);
            b->setIconSize((caption || nav) ? QSize(16, 16) : QSize(18, 18));
            b->setFixedSize(width, caption ? metrics::caption : (nav ? 31 : 34));
            b->setAccessibleName(a->text());
            if (!caption && !nav && width > 40)
                b->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
            return a;
        };
        auto action = [this, button](QToolBar *bar, QString name, QString icon, auto callback,
                                     QKeySequence key = {}, int width = 32, QString role = {}) {
            auto *a = bar->addAction(name);
            connect(a, &QAction::triggered, this, callback);
            if (!key.isEmpty())
                a->setShortcut(key);
            return button(bar, a, icon, width, role);
        };
        auto space = [](QToolBar *bar) {
            auto *stretch = new QWidget;
            stretch->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
            bar->addWidget(stretch);
        };
        if (const auto icon = platform::captionIcon(); !icon.isNull()) {
            auto *mark = new QLabel;
            mark->setObjectName("appMark");
            mark->setFixedSize(metrics::plus, metrics::caption);
            mark->setPixmap(icon.pixmap(20, 20));
            caption->addWidget(mark);
        }
        auto *strip = new QWidget;
        auto *layout = new QHBoxLayout(strip);
        strip->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        layout->addWidget(title);
        title->setStyleSheet("font-weight:bold; padding-left:3px");
        tabs->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
        layout->addWidget(tabs, 1);
        newTab = new QAction("新建标签页", this);
        newTab->setShortcut(QKeySequence::AddTab);
        addAction(newTab);
        bindIcon(newTab, "plus");
        connect(newTab, &QAction::triggered, this, [this] { send("paneNew"); });
        auto *plus = foldarc::tool(strip, newTab, 28, 30);
        layout->addWidget(plus);
        connect(newTab, &QAction::visibleChanged, plus,
                [this, plus] { plus->setVisible(newTab->isVisible()); });
        layout->addStretch(0);
        layout->addSpacing(metrics::plus);
        caption->addWidget(strip);
        action(
            caption, "首页", "home", [this] { send("home"); }, QKeySequence("Alt+Home"),
            metrics::systemButton);
        action(caption, "文件管理器", "folder", [this] { send("manager"); }, {}, metrics::systemButton);
        theme = action(
            caption, "切换主题", "moon",
            [this] {
                applyTheme(!foldarc::night);
                QSettings("FoldArc", "Desktop").setValue("dark", foldarc::night);
            },
            {}, metrics::systemButton);
        action(
            caption, "新建压缩包", "box", [this] { send("new"); }, QKeySequence::New, metrics::systemButton);
        action(
            caption, "设置", "gear", [this] { settings(); }, QKeySequence::Preferences,
            metrics::systemButton);

        action(commands, "新建", "newCircle", [this] { send("new"); }, {}, 72);
        action(commands, "打开", "explorer", [this] { open(); }, QKeySequence::Open);
        commands->addSeparator();
        cut = action(
            commands, "剪切", "cut", [this] { platform::putFiles(strings(view["paths"]), true); },
            QKeySequence::Cut);
        copy = action(
            commands, "复制", "copy", [this] { platform::putFiles(strings(view["paths"]), false); },
            QKeySequence::Copy);
        renameFile = action(
            commands, "重命名", "rename",
            [this] {
                auto files = strings(view["paths"]);
                if (files.size() == 1)
                    rename(files.first());
            },
            QKeySequence(Qt::Key_F2));
        pasteFiles = action(
            commands, "粘贴", "paste", [this] { paste(view["folderPath"].toString()); }, QKeySequence::Paste);
        deleteFiles = action(
            commands, "移入回收站", "trash", [this] { trash(strings(view["paths"])); }, QKeySequence::Delete);
        for (auto *a : {cut, copy, renameFile, pasteFiles, deleteFiles}) {
            mainList->addAction(a);
            a->setShortcutContext(Qt::WidgetWithChildrenShortcut);
        }
        connect(QApplication::clipboard(), &QClipboard::dataChanged, this, [this] { updateFileActions(); });
        commands->addSeparator();
        action(commands, "反选", "invert", [this] { send("invert"); });
        space(commands);
        lock = action(commands, "编辑", "lock", [this] { send("lock"); });
        lock->setCheckable(true);
        add = action(commands, "添加", "plus", [this] {
            auto files = QFileDialog::getOpenFileNames(this, "添加文件");
            if (!files.isEmpty())
                sendPaths("add", files);
        });
        save = action(commands, "保存", "save", [this] { saveAs(); }, QKeySequence::Save);
        test = action(commands, "测试", "verify", [this] { send("test"); });
        extract = action(
            commands, "解压到", "extract",
            [this] {
                auto p = QFileDialog::getExistingDirectory(this, "解压到");
                if (!p.isEmpty())
                    send("extract", 0, p);
            },
            {}, 90, "edge");
        compress = action(commands, "压缩所选", "box", [this] { send("compress"); }, {}, 104, "primary");
        compress->setProperty("accessKey", "packSelection");

        auto toggle = [this, button](QDockWidget *dock, QString icon) {
            auto *a = dock->toggleViewAction();
            navigation->addAction(a);
            button(navigation, a, icon, 28, "panelToggle");
        };
        toggle(folders, "tree");
        backAction = action(navigation, "后退", "left", [this] { send("back"); }, QKeySequence::Back, 28);
        nextAction =
            action(navigation, "前进", "right", [this] { send("forward"); }, QKeySequence::Forward, 28);
        upAction = action(navigation, "上一级", "up", [this] { send("up"); }, QKeySequence("Alt+Up"), 28);
        action(navigation, "刷新", "refresh", [this] { send("refresh"); }, QKeySequence::Refresh, 28);
        addressField = new foldarc::Field(path, true);
        navigation->addWidget(addressField);
        auto *addressKey = new QShortcut(QKeySequence("Ctrl+L"), this);
        connect(addressKey, &QShortcut::activated, this, [this] {
            if (navigation->isVisible())
                addressField->beginEditing();
        });
        connect(path, &QLineEdit::returnPressed, this, [this] {
            const auto target = path->text();
            mainList->setFocus();
            send("address", 0, target);
        });
        divide = action(navigation, "分栏", "split", [this] { send("paneSplit"); }, {}, 28);
        search->setPlaceholderText("搜索  " +
                                   QKeySequence(QKeySequence::Find).toString(QKeySequence::NativeText));
        search->setClearButtonEnabled(true);
        auto *query = new foldarc::Field(search, false);
        query->setMaximumWidth(metrics::search);
        navigation->addWidget(query);
        connect(search, &QLineEdit::textEdited, this, [this](const QString &s) { send("search", 0, s); });
        connect(search, &QLineEdit::returnPressed, this, [this] { send("search", 0, search->text()); });
        toggle(inspector, "side");
        auto *selectAll = new QShortcut(QKeySequence::SelectAll, mainList);
        selectAll->setContext(Qt::WidgetWithChildrenShortcut);
        connect(selectAll, &QShortcut::activated, this, [this] { send("all"); });
        auto *find = new QShortcut(QKeySequence::Find, this);
        connect(find, &QShortcut::activated, this, [this] {
            search->setFocus();
            search->selectAll();
        });
        previous =
            action(navigation, "上一页", "left", [this] { send("page", view["page"].toInt() - 1); }, {}, 28);
        pageItem = navigation->addWidget(page);
        next =
            action(navigation, "下一页", "right", [this] { send("page", view["page"].toInt() + 1); }, {}, 28);
    }
    QDockWidget *folders = new QDockWidget("目录", this);
    QTreeView *tree = new QTreeView;
    foldarc::DirectoryModel *directories = new foldarc::DirectoryModel(this);
    QToolBar *outputs = new QToolBar(this);
    OutputButton *published = new OutputButton;
    bool pendingMenu = false;
    int menuTab = 0;
    QString menuName;
    QPoint menuPos;
    QPointer<QThread> transferJob;
    QSet<int> looks;
    QFrame *details = new QFrame;
    QWidget *lookPage = new QWidget;
    QVBoxLayout *dockLayout = nullptr, *lookLayout = nullptr;
    bool expanded = false, restoreLook = false;
    QString lastAddress;
    void showContent() {
        const bool home = view["home"].toBool();
        const bool open = !home && looks.contains(active);
        if (expanded != open) {
            expanded = open;
            (open ? lookLayout : dockLayout)->addWidget(details);
            details->show();
        }
        pages->setCurrentWidget(home ? pages->widget(0) : open ? lookPage : split);
        for (auto *bar : {commands, navigation})
            bar->setVisible(!home && !open);
        for (auto *dock : {folders, inspector})
            dock->setVisible(!home && !open && !dock->property("hiddenByUser").toBool());
    }
    void quickLook(bool open, std::optional<bool> dock = {}) {
        if (view["home"].toBool()) return;
        if (dock) inspector->setProperty("hiddenByUser", !*dock);
        if (open) looks.insert(active);
        else looks.remove(active);
        showContent();
        (open ? static_cast<QWidget *>(preview) : mainList)->setFocus();
    }
    bool lookKey(int key) {
        if (!expanded) return false;
        switch (key) {
        case Qt::Key_Escape:
        case Qt::Key_Space:
            quickLook(false);
            break;
        case Qt::Key_Left:
        case Qt::Key_Right: {
            const auto chosen = mainList->selectedItems();
            const int delta = key == Qt::Key_Left ? -1 : 1;
            int i = chosen.isEmpty() ? (delta == 1 ? -1 : mainList->topLevelItemCount())
                                     : mainList->indexOfTopLevelItem(chosen.first());
            while (auto *next = mainList->topLevelItem(i += delta)) {
                auto row = mainList->row(next);
                if (!Listing::parentRow(row)) {
                    mainList->pick(row, false);
                    mainList->scrollToItem(next);
                    break;
                }
            }
            break;
        }
        case Qt::Key_Enter:
        case Qt::Key_Return: {
            auto selected = mainList->selectedItems();
            if (selected.size() == 1) enter(mainList->row(selected.first()));
            break;
        }
        default: return false;
        }
        return true;
    }

    foldarc::Keyboard *keyboard = nullptr;
    void installKeyboard() {
        keyboard = new foldarc::Keyboard(this);
        keyboard->dispatch = [this](QWidget *widget, QKeyEvent *e) {
            const auto key = e->key();
            const auto mods = e->modifiers();
            if (((key == Qt::Key_Return || key == Qt::Key_Enter) && mods == Qt::AltModifier) ||
                (key == Qt::Key_I && mods == Qt::ControlModifier)) {
                if (mainList->selectedItems().isEmpty())
                    return false;
                selectedProperties();
                return true;
            }
            const bool reverse = mods & Qt::ShiftModifier || key == Qt::Key_Backtab;
            const bool tab = key == Qt::Key_Tab || key == Qt::Key_Backtab;
            bool cycle = (mods & ~Qt::ShiftModifier) == Qt::ControlModifier;
#ifdef Q_OS_MACOS
            // Qt maps Command to Control and physical Control to Meta.
            cycle |= (mods & ~Qt::ShiftModifier) == Qt::MetaModifier;
#endif
            if (tabs->isVisible() && tabs->count() && !view["busy"].toBool()) {
                if (cycle && tab) {
                    tabs->setCurrentIndex((tabs->currentIndex() + tabs->count() + (reverse ? -1 : 1)) %
                                          tabs->count());
                    return true;
                }
                if (mods == Qt::ControlModifier && key >= '1' && key <= '9') {
                    auto index = foldarc::tabNumber(key - '0', tabs->count());
                    if (index >= 0) tabs->setCurrentIndex(index);
                    return true;
                }
                if (!mods && key == Qt::Key_F6 && !expanded && peer->isVisible()) {
                    send("paneActivate");
                    mainList->setFocus(Qt::ShortcutFocusReason);
                    return true;
                }
                if (mods == Qt::ControlModifier && key == Qt::Key_W && tabs->count() > 1) {
                    send("paneClose", active);
                    return true;
                }
            }
            if (view["home"].toBool()) return false;
            if (tab && !(mods & ~Qt::ShiftModifier)) {
                QList<QWidget *> stops;
                auto stop = [&stops](QWidget *w) {
                    if (w && w->isVisible() && w->isEnabled()) stops << w;
                };
                stop(tabs);
                for (auto *a : commands->actions())
                    if (commands->isVisible() && a->isVisible() && a->isEnabled() &&
                        qobject_cast<QToolButton *>(commands->widgetForAction(a))) {
                        stop(commands->widgetForAction(a));
                        break;
                    }
                stop(addressField);
                stop(search);
                stop(tree);
                for (int i = 0; i < split->count(); ++i) stop(split->widget(i));
                stop(reader->body());
                if (stops.isEmpty()) return false;
                int i = -1;
                for (int j = 0; j < stops.size(); ++j) {
                    auto *w = stops[j];
                    if (w == widget || w->isAncestorOf(widget) ||
                        (commands->isAncestorOf(w) && commands->isAncestorOf(widget))) i = j;
                }
                if (i < 0 && reverse) i = 0;
                auto *next = stops.at((i + stops.size() + (reverse ? -1 : 1)) % stops.size());
                if (next == addressField) addressField->beginEditing();
                else next->setFocus(reverse ? Qt::BacktabFocusReason : Qt::TabFocusReason);
                return true;
            }
            if (mods || qobject_cast<QLineEdit *>(widget)) return false;
            if (commands->isAncestorOf(widget) && (key == Qt::Key_Left || key == Qt::Key_Right)) {
                QList<QWidget *> tools;
                for (auto *a : commands->actions())
                    if (a->isVisible() && a->isEnabled() && qobject_cast<QToolButton *>(commands->widgetForAction(a)))
                        tools << commands->widgetForAction(a);
                if (!tools.isEmpty()) tools[(tools.indexOf(widget)+tools.size()+
                    (key == Qt::Key_Right ? 1 : -1)) % tools.size()]->setFocus(Qt::TabFocusReason);
                return true;
            }
            if (auto *button = qobject_cast<QToolButton *>(widget);
                button && (key == Qt::Key_Enter || key == Qt::Key_Return)) {
                button->click();
                return true;
            }
            if ((expanded || widget == reader || reader->isAncestorOf(widget)) &&
                !(tabs->isAncestorOf(widget) || widget == tabs) && reader->scrollKey(key))
                return true;
            if (expanded && (key == Qt::Key_Escape || !tabs->isAncestorOf(widget) && widget != tabs))
                return lookKey(key);
            if (!expanded && key == Qt::Key_Space && (widget == mainList || widget == peer)) {
                if (widget == peer) {
                    send("paneActivate");
                    looks.insert(panes["PeerID"].toInt());
                } else quickLook(true);
                return true;
            }
            return false;
        };
    }
    void createPanels() {
        folders->setWidget(tree);
        folders->setMinimumWidth(150);
        addDockWidget(Qt::LeftDockWidgetArea, folders);
        directories->setFilter(QDir::AllDirs | QDir::NoDotAndDotDot | QDir::Drives);
        directories->setOption(QFileSystemModel::DontUseCustomDirectoryIcons, true);
        tree->setModel(directories);
        for (int i = 1; i < directories->columnCount(); ++i)
            tree->hideColumn(i);
        tree->setHeaderHidden(true);
        tree->setUniformRowHeights(true);
        tree->setObjectName("folders");
        tree->setIconSize({18, 18});
        tree->setIndentation(14);
        tree->setTextElideMode(Qt::ElideMiddle);
        tree->setAnimated(false);
        tree->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        tree->setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
        tree->header()->setSectionResizeMode(0, QHeaderView::Stretch);
        tree->setExpandsOnDoubleClick(false);
        static foldarc::DirectoryArt directoryArt;
        directories->setIconProvider(&directoryArt);
        tree->setDragEnabled(true);
        tree->setContextMenuPolicy(Qt::CustomContextMenu);
        connect(tree, &QTreeView::clicked, this,
                [this](const QModelIndex &i) { send("address", 0, directories->filePath(i)); });
        connect(tree, &QWidget::customContextMenuRequested, this, [this](QPoint p) {
            auto i = tree->indexAt(p);
            if (!i.isValid())
                return;
            auto dir = directories->filePath(i);
            QMenu menu;
            menu.addAction(glyph("folder"), "打开", this, [this, dir] { send("address", 0, dir); });
            menu.addAction(glyph("plus"), "在新标签页中打开", this,
                           [this, dir] { send("paneFolder", 0, dir); })
                ->setEnabled(newTab->isEnabled());
            menu.addAction(glyph("app"), "在新窗口中打开", this, [this, dir] { send("window", 0, dir); });
            copyText(menu, "复制路径", dir);
            pasteAction(menu, dir, "粘贴到此文件夹");
            menu.exec(tree->viewport()->mapToGlobal(p));
        });

        published->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
        published->setIcon(glyph("zip"));
        published->setAutoRaise(true);
        published->setMaximumWidth(205);
        connect(published, &QToolButton::clicked, this, [this] { send("revealPacked"); });
        outputs->addWidget(published);
        outputs->addAction("定位", this, [this] { send("revealPacked"); });
        outputs->addAction("复制文件", this, [this] { platform::putFiles(published->files, false); });
        outputs->addAction("复制路径", this,
                           [this] { QApplication::clipboard()->setText(published->files.join("\n")); });
        outputs->addAction("更多", this, [this] {
            QMenu menu;
            menu.addAction(glyph("app"), "在新窗口中打开", this,
                           [this, p = published->files.first()] { send("window", 0, p); });
            if (view["archive"].toBool())
                menu.addAction(test);
            const auto label = platform::shareLabel(published->files);
            if (!label.isEmpty())
                menu.addAction(label, this,
                               [this, files = published->files] { platform::share(files, this); });
            platform::addFileActions(menu, published->files, this);
            menu.exec(QCursor::pos());
        });
        outputs->hide();
        statusBar()->addPermanentWidget(outputs);
    }
    void syncPanels(bool home, bool busy) {
        if (!home && folders->isVisible() && view["localFolder"].toBool()) {
            const auto dir = view["folderPath"].toString();
            if (!dir.isEmpty() && tree->property("path").toString() != dir) {
                tree->setProperty("path", dir);
                if (directories->rootPath().isEmpty())
                    directories->setRootPath(QDir::rootPath());
                auto index = directories->index(dir);
                tree->setCurrentIndex(index);
                tree->scrollTo(index, QAbstractItemView::EnsureVisible);
            }
        }
        published->files = strings(view["packedFiles"]);
        outputs->setVisible(!busy && !published->files.isEmpty());
        if (!published->files.isEmpty()) {
            auto label = published->files.size() == 1 ? QFileInfo(published->files.first()).fileName()
                                                      : QString("%1 个文件").arg(published->files.size());
            published->setText(published->fontMetrics().elidedText(label, Qt::ElideMiddle, 161));
            published->setToolTip(published->files.join("\n"));
        }
    }
    foldarc::TabTransfer tabTransfer;
    QString lastOp;
    QByteArray invitation = qgetenv("FOLDARC_TAB_JOIN");
    int outgoing = 0, importSlot = -1, beforeCount = 0, restoreScroll = 0;
    bool importing = false, joined = false, sent = false;
    QHash<int, int> scrolls;
    QString expected;
    void afterTransfer() {
        if (lastOp == "tabExport")
            tabTransfer.publish(view["wire"].toString());
        if (lastOp == "tabImport")
            importing = true;
        if (!importing || view["busy"].toBool())
            return;
        importing = false;
        const auto current = tabs->tabData(tabs->currentIndex()).toJsonObject();
        bool ok = view["error"].toString().isEmpty() && tabs->isVisible() && tabs->count() > beforeCount &&
                  current["Path"].toString() == expected;
        if (ok) {
            mainList->verticalScrollBar()->setValue(restoreScroll);
            if (restoreLook) quickLook(true);
            if (importSlot >= 0 && importSlot < tabs->count() - 1)
                send("paneMove", active, QString::number(importSlot));
        }
        joined = ok;
        tabTransfer.finish(ok);
    }
    void configureTransfer() {
        qunsetenv("FOLDARC_TAB_JOIN");
        tabTransfer.failed = [this] {
            importing = false;
            statusBar()->showMessage("标签页未能迁移，原窗口已保留", 4000);
        };
        tabTransfer.committed = [this] {
            sent = true;
#ifdef FOLDARC_UI_TEST
            if (qEnvironmentVariableIsSet("FOLDARC_TRANSFER_TEST"))
                return;
#endif
            if (tabs->count() > 1)
                send("paneClose", outgoing);
            else if (view["hasDirty"].toBool())
                send("home");
            else
                QTimer::singleShot(0, this, &QWidget::close);
        };
        tabTransfer.restore = [this](const QString &wire) {
            const auto at = QJsonDocument::fromJson(wire.toUtf8()).object()["current"].toObject();
            beforeCount = tabs->isVisible() ? tabs->count() : 0;
            if (beforeCount >= 8 || view["busy"].toBool() || at.isEmpty()) {
                tabTransfer.finish(false);
                return;
            }
            expected = at["path"].toString();
            restoreScroll = int(at["scroll"].toDouble());
            restoreLook = at["quickLook"].toBool();
            send("tabImport", 0, wire);
        };
        tabs->startMove = [this](int i) { moveTab(tabs->tabData(i).toJsonObject()["ID"].toInt(), i); };
        tabs->acceptTab = [this](QByteArray token, int slot) {
            if (token == tabTransfer.ticket) {
                send("paneMove", outgoing, QString::number(slot));
                tabTransfer.cancel();
            } else {
                importSlot = slot;
                tabTransfer.accept(token);
            }
        };
        if (!invitation.isEmpty())
            QTimer::singleShot(0, this, [this] { tabTransfer.accept(invitation); });
    }
    void moveTab(int id, int index = -1) {
        if (!id || view["busy"].toBool() || !tabTransfer.begin())
            return;
        outgoing = id;
        sent = false;
        int scroll = id == active ? mainList->verticalScrollBar()->value() : scrolls.value(id);
        if (panes["PeerID"].toInt() == id)
            scroll = peer->verticalScrollBar()->value();
        queue.enqueue(Frame{{"op", "tabExport"}, {"id", id}, {"scroll", scroll}, {"quickLook", looks.contains(id)}});
        pump();
        if (index >= 0) {
            auto *data = new QMimeData;
            data->setData(foldarc::TabTransfer::format, tabTransfer.ticket);
            QDrag drag(tabs);
            drag.setMimeData(data);
            auto rect = tabs->tabRect(index);
            auto captionImage = tabs->grab(rect);
            auto contents = mainList->grab().scaled(224, 144, Qt::KeepAspectRatio, Qt::SmoothTransformation);
            QPixmap card(qMax(224, rect.width()),
                         rect.height() + qRound(contents.height() / contents.devicePixelRatio()));
            card.fill(Qt::transparent);
            {
                QPainter painter(&card);
                painter.setOpacity(.90);
                painter.drawPixmap(0, 0, captionImage);
                painter.drawPixmap(0, rect.height(), contents);
            }
            drag.setPixmap(card);
            drag.setHotSpot({22, rect.height() / 2});
            auto result = drag.exec(Qt::MoveAction);
            if (tabTransfer.ticket.isEmpty())
                return;
            if (result == Qt::MoveAction) {
                tabTransfer.expire();
                return;
            }
            if (frameGeometry().contains(QCursor::pos()) ||
                QApplication::mouseButtons().testFlag(Qt::LeftButton)) {
                tabTransfer.cancel();
                return;
            }
        }
        send("tabWindow", 0, QString::fromLatin1(tabTransfer.ticket));
        tabTransfer.expire();
    }
    void fillTabs(QMenu &menu, Frame tab) {
        const auto dir = tab["Path"].toString();
        const int id = tab["ID"].toInt();
        const bool paired = tab["Part"].toInt() != 0;
        menu.addAction(glyph("plus"), "新建标签页", this, [this] { send("paneNew"); })
            ->setEnabled(newTab->isEnabled());
        menu.addAction(glyph("copy"), "复制标签页", this,
                       [this, dir] { send(dir.isEmpty() ? "paneRoot" : "paneFolder", 0, dir); })
            ->setEnabled(newTab->isEnabled());
        menu.addAction(glyph("app"), "移动到新窗口", this, [this, id] { moveTab(id); });
        if (!dir.isEmpty()) {
            menu.addAction(glyph("app"), "在新窗口中打开", this, [this, dir] { send("window", 0, dir); });
            copyText(menu, "复制路径", dir);
        }
        menu.addSeparator();
        for (auto item : {qMakePair("左右分栏", "right"), qMakePair("上下分栏", "bottom")})
            menu.addAction(glyph("split"), item.first, this,
                           [this, id, item] { send("paneDock", id, item.second); })
                ->setEnabled(paired || id != active || newTab->isEnabled());
        menu.addAction(glyph("split"), "解除分栏", this, [this, id] { send("paneDetach", id); })
            ->setEnabled(paired);
        menu.addSeparator();
        for (auto item : {qMakePair("关闭标签页", "paneClose"), qMakePair("关闭其他标签页", "paneKeep")})
            menu.addAction(glyph("close"), item.first, this, [this, id, item] { send(item.second, id); })
                ->setEnabled(tabs->count() > 1);
    }
    void tabMenu(QPoint point) {
        QMenu menu;
        int i = tabs->tabAt(point);
        if (i >= 0)
            fillTabs(menu, tabs->tabData(i).toJsonObject());
        else
            menu.addAction(newTab);
        menu.exec(tabs->mapToGlobal(point));
    }
    void copyText(QMenu &menu, QString label, QString text) {
        menu.addAction(glyph("copy"), label, this, [text] { QApplication::clipboard()->setText(text); });
    }
    void rename(const QString &path) {
        const QFileInfo info(path);
        bool ok = false;
        const auto name =
            QInputDialog::getText(this, "重命名", "名称", QLineEdit::Normal, info.fileName(), &ok);
        if (!ok || name == info.fileName())
            return;
        if (name.isEmpty() || name == "." || name == ".." || name.contains('/') ||
            !info.dir().rename(info.fileName(), name)) {
            QMessageBox::warning(this, "重命名", "名称无效、目标已存在或无法修改");
            return;
        }
        send("refresh");
    }
    void trash(const QStringList &files) {
        if (QMessageBox::question(this, "移入回收站", QString("将 %1 项移入回收站？").arg(files.size()),
                                  QMessageBox::Yes | QMessageBox::Cancel,
                                  QMessageBox::Cancel) != QMessageBox::Yes)
            return;
        for (const auto &path : files) {
            QFile file(path);
            if (!file.moveToTrash()) {
                QMessageBox::warning(this, "移入回收站", file.errorString());
                break;
            }
        }
        send("refresh");
    }
    void properties(Frame row, const QStringList &files) {
        QMessageBox info(this);
        info.setWindowTitle("属性");
        info.setTextFormat(Qt::PlainText);
        info.setText(files.size() > 1 ? QString("已选择 %1 项").arg(files.size()) : Listing::name(row));
        info.setInformativeText(files.size() > 1 ? files.join("\n")
                                                 : QStringList{Listing::path(row), row["type"].toString(),
                                                               row["size"].toString(), row["date"].toString()}
                                                       .join("\n")
                                                       .trimmed());
        if (files.size() == 1 && files == strings(view["paths"])) {
            QStringList values;
            for (const auto &value : currentFacts) {
                auto pair = value.toObject();
                values << pair["label"].toString() + "   " + pair["value"].toString();
            }
            if (!values.isEmpty())
                info.setInformativeText(values.join("\n"));
        }
        info.exec();
    }
    void selectedProperties() {
        auto selected = mainList->selectedItems();
        if (!selected.isEmpty())
            properties(mainList->row(selected.first()), strings(view["paths"]));
    }
    void refreshFacts() {
        auto paths = strings(view["paths"]);
        for (auto *action : propertiesActions)
            action->setVisible(view["selected"].toInt() > 0);
        const auto path = paths.size() == 1 && view["localFolder"].toBool() && details->isVisible()
                              ? paths.first()
                              : QString{};
        if (facts.request(std::filesystem::path(path.toStdString()))) {
            currentFacts = {};
            if (path.isEmpty())
                factsPoll.stop();
            else
                factsPoll.start(60);
        }
    }
    void fileActions(QMenu &menu, const QStringList &files, const QString &destination, bool into = false) {
        auto *actions = new QWidgetAction(&menu);
        auto *bar = new QWidget;
        auto *layout = new QHBoxLayout(bar);
        layout->setContentsMargins(4, 2, 4, 2);
        layout->setSpacing(0);
        auto addAction = [&](QString icon, QString label, auto fn) {
            auto *button = new QToolButton(bar);
            button->setAutoRaise(true);
            button->setFixedSize(ActionWidth, ActionHeight);
            button->setAccessibleName(label);
            button->setToolTip(label);
            button->setIcon(glyph(icon, "ink"));
            button->setIconSize(QSize(18, 18));
            connect(button, &QToolButton::clicked, this, [&menu, fn] {
                menu.close();
                fn();
            });
            layout->addWidget(button);
            return button;
        };
        const bool picked = !files.isEmpty();
        addAction("cut", "剪切", [files] { platform::putFiles(files, true); })->setEnabled(picked);
        addAction("copy", "复制", [files] { platform::putFiles(files, false); })->setEnabled(picked);
        addAction("paste", into ? "粘贴到此文件夹" : "粘贴", [this, destination] {
            paste(destination);
        })->setEnabled(canPaste(destination));
        addAction("rename", "重命名", [this, files] {
            rename(files.first());
        })->setEnabled(files.size() == 1);
        const auto label = picked ? platform::shareLabel(files) : QString{};
        addAction("share", label.isEmpty() ? "共享" : label, [this, files] {
            platform::share(files, this);
        })->setEnabled(!label.isEmpty());
        addAction("trash", "移入回收站", [this, files] { trash(files); })->setEnabled(picked);
        layout->addStretch();
        actions->setDefaultWidget(bar);
        menu.addAction(actions);
        menu.addSeparator();
    }
    void paste(const QString &folder) {
        const auto *clip = QApplication::clipboard()->mimeData();
        if (!clip || folder.isEmpty() || transferJob)
            return;
        QStringList files;
        for (const auto &url : clip->urls())
            if (url.isLocalFile())
                files << url.toLocalFile();
        if (files.isEmpty())
            return;
        bool move = platform::clipboardCut();
        if (move && QMessageBox::question(
                        this, "移动", QString("将 %1 项移动到 %2？").arg(files.size()).arg(folder),
                        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes)
            return;
        statusBar()->showMessage(move ? "正在移动…" : "正在复制…");
        auto *worker = QThread::create([this, files, folder, move] {
            auto error = transfer(files, folder, move);
            QMetaObject::invokeMethod(
                this,
                [this, error] {
                    if (!error.isEmpty())
                        QMessageBox::warning(this, "文件操作", error);
                    send("refresh");
                },
                Qt::QueuedConnection);
        });
        transferJob = worker;
        connect(worker, &QThread::finished, worker, &QObject::deleteLater);
        worker->start(QThread::LowPriority);
    }
    bool canPaste(const QString &dir) const {
        auto *clip = QApplication::clipboard()->mimeData();
        return !transferJob && !dir.isEmpty() && clip && clip->hasUrls();
    }
    void pasteAction(QMenu &menu, const QString &dir, QString caption) {
        menu.addAction(glyph("paste"), caption, this, [this, dir] { paste(dir); })->setEnabled(canPaste(dir));
    }
    void fillBackground(QMenu &menu) {
        if (view["localFolder"].toBool()) {
            auto folder = view["folderPath"].toString();
            fileActions(menu, {}, folder);
            menu.addAction(glyph("adddir"), "新建文件夹…", this, [this, folder] {
                const auto name = QInputDialog::getText(this, "新建文件夹", "名称");
                if (name.isEmpty())
                    return;
                if (name == "." || name == ".." || name.contains('/') || !QDir(folder).mkdir(name)) {
                    QMessageBox::warning(this, "新建文件夹", "名称无效、目标已存在或无法创建");
                    return;
                }
                send("refresh");
            });
            copyText(menu, "复制当前路径", folder);
            menu.addAction(glyph("explorer"), "在系统文件管理器中打开", this,
                           [folder] { QDesktopServices::openUrl(QUrl::fromLocalFile(folder)); });
            platform::addFileActions(menu, {folder}, this);
            menu.addAction(glyph("refresh"), "刷新", this, [this] { send("refresh"); });
            menu.addSeparator();
        }
        if (view["archive"].toBool() || view["draft"].toBool()) {
            if (lock->isEnabled())
                menu.addAction(lock);
            menu.addAction(add);
            menu.addAction(save);
            if (!view["draft"].toBool()) {
                menu.addAction(extract);
                menu.addAction(test);
            }
            menu.addSeparator();
        }
        auto *sort = menu.addMenu(glyph("sort"), "排序");
        for (auto by : {qMakePair("名称", "name"), qMakePair("类型", "type"), qMakePair("大小", "size"),
                        qMakePair("修改时间", "modified")})
            sort->addAction(by.first, this, [this, by] { send("sort", 0, by.second); });
        for (auto op : {qMakePair("全选", "all"), qMakePair("反选", "invert"), qMakePair("取消选择", "none")})
            menu.addAction(op.first, this, [this, op] { send(op.second); });
        menu.addSeparator();
        menu.addAction(folders->toggleViewAction());
        menu.addAction(inspector->toggleViewAction());
    }
    void fillMenu(QMenu &menu, Frame row) {
        if (row.isEmpty()) {
            fillBackground(menu);
            return;
        }
        auto p = Listing::path(row);
        bool local = view["localFolder"].toBool() && QDir::isAbsolutePath(p);
        auto files = local ? strings(view["paths"]) : QStringList{};
        if (local && !files.contains(p))
            files = {p};
        bool single = local ? files.size() == 1 : view["selected"].toInt() <= 1;
        if (local) {
            const bool into = single && Listing::folder(row);
            fileActions(menu, files, into ? p : view["folderPath"].toString(), into);
        }
        if (single)
            menu.addAction(glyph(fileGlyph(row["icon"].toString())),
                           Listing::folder(row) ? "打开文件夹"
                                                : (row["archive"].toBool() ? "打开压缩包" : "打开文件"),
                           this, [this, row] { enter(row); });
        if (local)
            platform::addFileActions(menu, files, this);
        if (single && Listing::folder(row) && QDir::isAbsolutePath(p)) {
            menu.addAction(glyph("plus"), "在新标签页中打开", this, [this, p] { send("paneFolder", 0, p); })
                ->setEnabled(newTab->isEnabled());
            if (!local)
                menu.addAction(glyph("app"), "在新窗口中打开", this, [this, p] { send("window", 0, p); });
        }
        if (local) {
            if (single && row["archive"].toBool()) {
                menu.addAction(glyph("smart"), "智能解压", this, [this] { send("archiveSmart"); });
                menu.addAction(glyph("extract"), "解压到同名文件夹", this,
                               [this] { send("archiveExtract"); });
                menu.addAction(glyph("verify"), "校验压缩包", this, [this] { send("archiveTest"); });
            }
            if (single)
                menu.addSeparator();
            auto *copyAs = menu.addMenu(glyph("copy"), "复制路径或文件名");
            copyText(*copyAs, "复制路径", files.join("\n"));
            QStringList names;
            for (const auto &file : files)
                names << QFileInfo(file).fileName();
            copyText(*copyAs, "复制文件名", names.join("\n"));
            auto *pack = menu.addMenu(glyph("box"), "压缩");
            pack->addAction(glyph("box"), "压缩所选…", this, [this] { compress->trigger(); })
                ->setEnabled(compress->isEnabled());
            pack->addAction(glyph("zip"), "快速压缩为 ZIP", this, [this] { send("packNow"); });
            pack->addAction(glyph("zip"), "快速压缩为 7Z", this, [this] { send("packSeven"); });
            if (!single)
                pack->addAction(glyph("zip"), "分别压缩为 ZIP", this, [this] { send("packEach"); });
        } else if (view["archive"].toBool() || view["draft"].toBool()) {
            if (!view["draft"].toBool()) {
                menu.addAction(extract);
                menu.addAction("智能解压", this, [this] { send("smart"); });
                menu.addAction(test);
                menu.addAction(lock);
            }
            menu.addAction(add);
            menu.addAction("从压缩包中移除", this, [this] { send("archiveRemove"); })
                ->setEnabled(add->isEnabled() && view["selected"].toInt() > 0);
            menu.addAction(save);
        }
        if (!local) {
            menu.addSeparator();
            QStringList names;
            for (const auto &v : view["rows"].toArray())
                if (v.toObject()["selected"].toBool())
                    names << Listing::name(v.toObject());
            if (names.isEmpty())
                names << Listing::name(row);
            copyText(menu, "复制文件名", names.join("\n"));
            if (!p.isEmpty())
                copyText(menu, "复制路径", p);
        }
        menu.addAction(glyph("info"), "属性", this, [this, row, files] { properties(row, files); });
        if (local && single) {
            auto *more = menu.addMenu(glyph("more"), "更多");
            if (Listing::folder(row) || row["archive"].toBool())
                more->addAction(glyph("app"), "在新窗口中打开", this, [this, p] { send("window", 0, p); });

            more->addAction(glyph("explorer"), view["revealLabel"].toString("在文件管理器中显示"), this,
                            [this, row, p] { send("revealItems", Listing::id(row), p); });
        }
    }
    void listMenu(Listing *source, QPoint point) {
        auto row = source->row(source->itemAt(point));
        if (Listing::parentRow(row))
            return;
        auto pos = source->viewport()->mapToGlobal(point);
        if (source == peer || (!row.isEmpty() && !row["selected"].toBool())) {
            pendingMenu = true;
            menuPos = pos;
            menuTab = source == peer ? panes["PeerID"].toInt() : active;
            menuName = Listing::name(row);
            if (source == peer && (row.isEmpty() || row["Selected"].toBool() || row["selected"].toBool()))
                send("paneActivate");
            else
                source->pick(row, false);
            return;
        }
        popupMenu(row, pos);
    }
    void popupMenu(Frame row, QPoint pos) {
        QMenu menu;
        fillMenu(menu, row);
        menu.exec(pos);
    }
    void finishMenu() {
        if (!pendingMenu || awaiting || !queue.isEmpty() || view["busy"].toBool())
            return;
        pendingMenu = false;
        if (active != menuTab || !view["error"].toString().isEmpty())
            return;
        if (menuName.isEmpty()) {
            popupMenu({}, menuPos);
            return;
        }
        for (auto v : view["rows"].toArray()) {
            auto row = v.toObject();
            if (Listing::name(row) == menuName && row["selected"].toBool()) {
                popupMenu(row, menuPos);
                return;
            }
        }
    }
    void enter(Frame row) {
        if (Listing::parentRow(row)) {
            send("up");
            return;
        }
        const auto path = Listing::path(row);
        if (view["locationGrid"].toBool())
            send("address", 0, path);
        else if (view["localFolder"].toBool() && !Listing::folder(row) && !row["archive"].toBool() &&
                 QDir::isAbsolutePath(path))
            send("openDefault", Listing::id(row), path);
        else
            send("enter", Listing::id(row));
    }
    // Keep metrics structured across backends. Let the document lay out both
    // columns when the preview pane is resized, without padding values with spaces.
    void showDetails(const QString &text, const QJsonArray &pairs) {
        preview->setPlainText(text.trimmed());
        if (pairs.isEmpty())
            return;
        QTextCursor cursor(preview->document());
        QTextTableFormat table;
        table.setBorder(0);
        table.setCellPadding(5);
        table.setCellSpacing(0);
        table.setWidth(QTextLength(QTextLength::PercentageLength, 100));
        auto *grid = cursor.insertTable(pairs.size(), 2, table);
        for (int i = 0; i < pairs.size(); ++i) {
            const auto pair = pairs.at(i).toObject();
            auto label = grid->cellAt(i, 0).firstCursorPosition();
            QTextCharFormat muted;
            muted.setForeground(foldarc::palette["secondary"]);
            label.insertText(pair["label"].toString(), muted);
            auto value = grid->cellAt(i, 1).firstCursorPosition();
            QTextBlockFormat right;
            right.setAlignment(Qt::AlignRight);
            value.setBlockFormat(right);
            value.insertText(pair["value"].toString());
        }
    }
    void populateTabs() {
        QSignalBlocker guard(tabs);
        auto items = panes["Items"].toArray();
        QSet<int> live;
        active = 0;
        while (tabs->count() > items.size())
            tabs->removeTab(tabs->count() - 1);
        for (int i = 0; i < items.size(); ++i) {
            auto t = items.at(i).toObject();
            if (i >= tabs->count())
                tabs->insertPage();
            const auto path = t["Path"].toString();
            tabs->setTabText(i, foldarc::locationName(path, t["Title"].toString()));
            tabs->setTabData(i, t);
            live.insert(t["ID"].toInt());
            tabs->setTabToolTip(i, path.isEmpty() ? tabs->tabText(i) : path);
            if (t["Active"].toBool()) {
                tabs->setCurrentIndex(i);
                active = t["ID"].toInt();
            }
        }
        bool visible = panes["Open"].toBool();
        if (!visible) active = 0;
        live.insert(0);
        looks.intersect(live);
        tabs->setVisible(visible);
        tabs->setMaximumWidth(qMax(1, tabs->count()) * metrics::tabWidth);
        tabs->refreshArt();
        title->setVisible(!visible);
        divide->setVisible(visible);
        newTab->setVisible(visible);
        newTab->setEnabled(items.size() < 8);
        divide->setToolTip(panes["Split"].toBool() ? "解除分栏" : "分栏");
        divide->setChecked(panes["Split"].toBool());
    }
    void apply() {
        panes = view["panes"].toObject();
        const int lastActive = active;
        if (active)
            scrolls[active] = mainList->verticalScrollBar()->value();
        populateTabs();
        bool home = view["home"].toBool(), busy = view["busy"].toBool(), dual = panes["Split"].toBool();
        const auto address = view["address"].toString();
        if (home || (!busy && active == lastActive && lastAddress != address))
            looks.remove(active);
        lastAddress = address;
        showContent();
        const auto directory = view["folderPath"].toString();
        const auto location = foldarc::locationName(directory, view["title"].toString());
        setWindowTitle(location + "  ·  FoldArc");
        statusBar()->setVisible(!home);
        updateFileActions();
        backAction->setEnabled(view["canBack"].toBool());
        nextAction->setEnabled(view["canForward"].toBool());
        upAction->setEnabled(view["canUp"].toBool());
        syncPanels(home, busy);
        const auto status = view["status"].toString();
        QStringList fields{view["kind"].toString(), view["summary"].toString(),
                           status.isEmpty() && !busy ? QStringLiteral("就绪") : status};
        fields.removeAll(QString());
        statusBar()->showMessage(fields.join("   "));
        progress->setVisible(busy);
        if (!search->hasFocus())
            search->setText(view["query"].toString());
        addressField->setAddress(view["address"].toString(), directory);
        auto number = view["page"].toInt(), count = qMax(1, view["pages"].toInt());
        previous->setVisible(count > 1);
        previous->setEnabled(number > 0);
        next->setVisible(count > 1);
        next->setEnabled(number + 1 < count);
        pageItem->setVisible(count > 1);
        page->setText(QString("%1 / %2").arg(number + 1).arg(count));
        QString key = QString::number(active) + "|" + view["address"].toString() + "|" +
                      QString::number(number) + "|" + view["query"].toString();
        const bool canUp = view["canUp"].toBool() && number == 0 && view["query"].toString().isEmpty();
        const auto column = [](QString sort) {
            return sort == "type" ? 1 : sort == "size" ? 2 : (sort == "date" || sort == "modified") ? 3 : 0;
        };
        mainList->header()->setSortIndicator(column(view["sort"].toString()), view["desc"].toBool()
                                                                                  ? Qt::DescendingOrder
                                                                                  : Qt::AscendingOrder);
        mainList->populate(view["rows"].toArray(), key, canUp);
        if (lastActive != active)
            mainList->verticalScrollBar()->setValue(scrolls.value(active));
        peer->setVisible(dual);
        if (dual) {
            split->setOrientation(panes["Stacked"].toBool() ? Qt::Vertical : Qt::Horizontal);
            int index = panes["PeerLeft"].toBool() ? 0 : 1;
            if (split->indexOf(peer) != index)
                split->insertWidget(index, peer);
            const auto peerView = panes["PeerView"].toObject();
            const bool peerUp = peerView["canUp"].toBool(peerView["CanUp"].toBool()) &&
                                peerView["Query"].toString(peerView["query"].toString()).isEmpty() &&
                                !panes["PeerPage"].toInt();
            peer->populate(panes["PeerRows"].toArray(),
                           QString::number(panes["PeerID"].toInt()) + "|" + panes["PeerTitle"].toString(),
                           peerUp);
            int ratio = panes["Ratio"].toInt(500);
            if (!resizeDelay.isActive())
                split->setSizes({ratio, 1000 - ratio});
        }
        auto archive = view["archive"].toBool(), draft = view["draft"].toBool();
        for (auto *a : {lock, add, save, test, extract})
            a->setVisible(archive || draft);
        compress->setVisible(!archive && !draft);
        lock->setEnabled(archive && !draft && !view["fixedLock"].toBool());
        lock->setChecked(archive && !draft && !view["locked"].toBool(true));
        save->setEnabled(draft || lock->isChecked());
        add->setEnabled(draft || (archive && !view["locked"].toBool(true)));
        extract->setEnabled(archive && !draft);
        test->setEnabled(archive && !draft);
        compress->setEnabled((view["localFolder"].toBool() && view["selected"].toInt() > 0) ||
                             (dual && (panes["PeerView"].toObject()["selected"].toInt() > 0 ||
                                       panes["PeerView"].toObject()["Selected"].toInt() > 0)));
        auto titleText = view["previewTitle"].toString();
        auto info = view["previewInfo"].toString();
        auto selected = mainList->selectedItems();
        QString kind = view["archive"].toBool() ? "zip"
                       : view["locationGrid"].toBool() ? "system"
                                                       : foldarc::directoryKind(directory);
        if (selected.size() == 1) {
            auto row = mainList->row(selected.first());
            kind = row["icon"].toString();
            if (titleText.isEmpty())
                titleText = Listing::name(row);
            if (info.isEmpty())
                info = row["type"].toString() + "   ·   " + row["size"].toString();
        }
        refreshFacts();
        const bool overview = view["selected"].toInt() == 0;
        if (overview && view["localFolder"].toBool()) {
            titleText = foldarc::locationName(directory, titleText);
            info = "本地文件  ·  " + view["summary"].toString();
        }
        if (titleText.isEmpty())
            titleText = location;
        detailsTitle->setText(detailsTitle->fontMetrics().elidedText(titleText, Qt::ElideMiddle,
                                                                     qMax(140, details->width() - 32)));
        detailsTitle->setToolTip(titleText);
        detailsMeta->setText(info.isEmpty() ? view["summary"].toString() : info);
        art->setPixmap(glyph(fileGlyph(kind), "secondary", 78).pixmap(78, 78));
        const bool image = reader->updateContent(view, view["address"].toString() + "|" + titleText + "|" +
                                                           QString::number(active));
        art->setVisible(!image);
        if (!image && (overview || view.contains("text") || view["resetPreview"].toBool() ||
                       view["selected"].toInt() != 1))
            showDetails(view["text"].toString(),
                        overview ? view["pairs"].toArray()
                                 : (view["text"].toString().isEmpty() ? currentFacts : QJsonArray{}));
        if (busy || view["previewPending"].toBool())
            poll.start(busy ? 70 : 110);
        else if (view["dialog"].isObject()) {
            auto d = view["dialog"].toObject();
            QString title = d["Title"].toString(),
                    detail = d["Detail"].toString() + "\n" + d["Note"].toString();
            if (d["Input"].toBool() || d["Secret"].toBool()) {
                bool ok;
                QString result = QInputDialog::getText(
                    this, title, detail, d["Secret"].toBool() ? QLineEdit::Password : QLineEdit::Normal,
                    d["Name"].toString(), &ok);
                send("answer", ok ? 1 : 0, result);
            } else {
                QMessageBox box(QMessageBox::Question, title, detail, QMessageBox::Cancel, this);
                QList<QAbstractButton *> answers;
                for (auto key : {"Primary", "Secondary", "Other"}) {
                    auto label = d[key].toString();
                    answers.append(label.isEmpty() ? nullptr : box.addButton(label, QMessageBox::ActionRole));
                }
                box.exec();
                send("answer", box.clickedButton() ? answers.indexOf(box.clickedButton()) + 1 : 0);
            }
        } else if (!view["error"].toString().isEmpty()) {
            statusBar()->showMessage(view["error"].toString());
            if (home)
                QMessageBox::warning(this, "FoldArc", view["error"].toString());
        }
    }
    void closeEvent(QCloseEvent *e) override {
        if (view["busy"].toBool() || awaiting || transferJob) {
            e->ignore();
            return;
        }
        if (view["hasDirty"].toBool() && QMessageBox::question(this, "FoldArc", "放弃未保存的修改？",
                                                               QMessageBox::Yes | QMessageBox::Cancel,
                                                               QMessageBox::Cancel) != QMessageBox::Yes)
            e->ignore();
    }
    void dragEnterEvent(QDragEnterEvent *e) override {
        if (e->mimeData()->hasFormat(foldarc::TabTransfer::format)) {
            e->acceptProposedAction();
            return;
        }
        if (e->mimeData()->hasUrls()) {
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
    void dropEvent(QDropEvent *e) override {
        if (e->mimeData()->hasFormat(foldarc::TabTransfer::format)) {
            auto token = e->mimeData()->data(foldarc::TabTransfer::format);
            if (token == tabTransfer.ticket) {
                const QPoint pos = split->mapFrom(this, e->position().toPoint());
                if (split->rect().contains(pos)) {
                    double x = double(pos.x()) / split->width(), y = double(pos.y()) / split->height();
                    send("paneDock", outgoing,
                         qMin(x, 1 - x) < qMin(y, 1 - y) ? (x < .5 ? "left" : "right")
                                                         : (y < .5 ? "top" : "bottom"));
                }
                tabTransfer.cancel();
            } else
                tabs->acceptTab(token, -1);
            e->acceptProposedAction();
            return;
        }
        auto urls = e->mimeData()->urls();
        QStringList files;
        for (const auto &url : urls)
            if (url.isLocalFile())
                files << url.toLocalFile();
        if (files.isEmpty())
            return;
        if (add->isEnabled())
            sendPaths("add", files);
        else if (files.size() == 1)
            send("open", 0, files.first());
        else
            sendPaths("new", files);
        e->setDropAction(Qt::CopyAction);
        e->accept();
    }

  public:
#ifdef FOLDARC_UI_TEST
    int verify() {
        auto settled = [this] {
            QElapsedTimer limit;
            limit.start();
            do {
                QCoreApplication::processEvents(QEventLoop::AllEvents, 50);
                if (!awaiting && queue.isEmpty() && !view["busy"].toBool() &&
                    !view["previewPending"].toBool() && !view.isEmpty()) {
                    if (!view["error"].toString().isEmpty())
                        qWarning() << view["error"].toString();
                    return view["error"].toString().isEmpty();
                }
                QThread::msleep(10);
            } while (limit.elapsed() < 4500);
            qWarning() << "timeout" << view["status"] << view["busy"];
            return false;
        };
        if (!invitation.isEmpty()) {
            QElapsedTimer t;
            t.start();
            while (t.elapsed() < 8000 && !joined) {
                QCoreApplication::processEvents();
                QThread::msleep(10);
            }
            if (!joined || !settled())
                return 41;
            const auto found = mainList->findItems("example.txt", Qt::MatchExactly);
            return expanded && tabs->isVisible() && found.size() == 1 && found.first()->checkState(0) == Qt::Checked &&
                           grab().save("transferred.png")
                       ? 0
                       : 42;
        }
        if (!settled() || !mainList->isVisible() || !mainList->topLevelItemCount())
            return 3;
        auto files = mainList->findItems("example.txt", Qt::MatchExactly);
        if (files.size() != 1)
            return 4;
        auto toggle = [&] {
            mainList->setCurrentItem(files.first());
            QKeyEvent key(QEvent::KeyPress, Qt::Key_Space, Qt::ControlModifier);
            QApplication::sendEvent(mainList, &key);
            return settled();
        };
        if (!toggle() || files.first()->checkState(0) != Qt::Checked)
            return 5;
        auto snapshot = [this](const QString &name) {
            QCoreApplication::processEvents();
            return grab().save(name + ".png");
        };
        applyTheme(false);
        if (preview->toPlainText().trimmed().isEmpty())
            return 30;
        if (qEnvironmentVariableIsSet("FOLDARC_MEASURE")) {
            QFile ready("idle.ready");
            if (!ready.open(QIODevice::WriteOnly))
                return 52;
            ready.close();
            QEventLoop idle;
            QTimer::singleShot(1400, &idle, &QEventLoop::quit);
            idle.exec();
        }
        if (!snapshot("desktop"))
            return 6;
        auto pressKey = [](QWidget *w, int key, Qt::KeyboardModifiers mods = {}) {
            QKeyEvent press(QEvent::KeyPress, key, mods), release(QEvent::KeyRelease, key, mods);
            QApplication::sendEvent(w, &press);
            QApplication::sendEvent(w, &release);
        };
        {
            QTemporaryDir sample;
            if (!sample.isValid() || !QDir(sample.path()).mkdir("Nested"))
                return 81;
            QFile file(sample.filePath("Nested/small.txt"));
            if (!file.open(QIODevice::WriteOnly) || file.write("FoldArc") != 7)
                return 82;
            file.close();
            auto path = std::filesystem::u8path(sample.path().toUtf8().constData());
            auto active = [] { return false; };
            auto info = foldarc::facts::read(path, active);
            if (!info.known || info.partial || info.dirs != 1 || info.files != 1 || info.size != 7 ||
                !foldarc::facts::read(path, active, 1).partial)
                return 83;
        }
        {
            const auto html = preview->toHtml();
            preview->setPlainText(QStringLiteral("FoldArc\n").repeated(200));
            QCoreApplication::processEvents();
            auto *scroll = preview->verticalScrollBar();
            pressKey(preview, Qt::Key_End);
            if (!scroll->maximum() || scroll->value() != scroll->maximum())
                return 84;
            pressKey(preview, Qt::Key_Up);
            if (scroll->value() >= scroll->maximum())
                return 85;
            pressKey(preview, Qt::Key_Home);
            if (scroll->value() != 0)
                return 86;
            preview->setHtml(html);
        }
        pressKey(mainList, Qt::Key_Space);
        if (!expanded || !tabs->isVisible() || inspector->isVisible() ||
            !details->isVisible() || !snapshot("quick-look")) return 53;
        pressKey(preview, Qt::Key_Escape);
        if (expanded || !inspector->isVisible() || !mainList->isVisible()) return 54;
        pressKey(mainList, Qt::Key_Alt);
        if (!snapshot("keyboard")) return 55;
        pressKey(mainList, Qt::Key_Escape);
        // Run the real popup event loop and select a command by name.
        QTimer::singleShot(0, this, [this] {
            auto *popup = findChild<QDialog *>("commands");
            if (!popup) return;
            auto *filter = popup->findChild<QLineEdit *>();
            filter->setText("快速查看");
            popup->grab().save("commands.png");
            emit filter->returnPressed();
            if (popup->isVisible()) popup->reject();
        });
        keyboard->palette();
        if (!expanded || !tabs->isVisible()) return 56;
        qputenv("FOLDARC_TRANSFER_TEST", "1");
        moveTab(active);
        QElapsedTimer waitForTab;
        waitForTab.start();
        while (waitForTab.elapsed() < 11000 && (!sent || !QFile::exists("transferred.png"))) {
            QCoreApplication::processEvents();
            QThread::msleep(10);
        }
        qunsetenv("FOLDARC_TRANSFER_TEST");
        quickLook(false);
        if (!sent || !QFile::exists("transferred.png"))
            return 43;
        auto menuCheck = [this](bool single) {
            QMenu menu;
            auto row = mainList->row(mainList->currentItem());
            fillMenu(menu, row);
            menu.ensurePolished();
            menu.resize(menu.sizeHint());
            auto buttons = menu.findChildren<QToolButton *>();
            if (buttons.size() != 6)
                return false;
            for (int i = 0; i < buttons.size(); ++i) {
                auto *b = buttons[i];
                if (b->size() != QSize(ActionWidth, ActionHeight) || b->icon().isNull() ||
                    b->toolTip().isEmpty() || (i != 4 && i != 2 && b->isEnabled() != (single || i != 3)))
                    return false;
            }
            return menu.grab().save(single ? "menu.png" : "multi-menu.png");
        };
        auto checkLayout = [this] {
            const auto origin = tabs->mapTo(this, QPoint());
            const auto control = caption->widgetForAction(theme)->geometry();
            auto *entry = mainList->topLevelItem(1);
            return caption->y() == 0 && origin.y() == 0 && tabs->height() == metrics::caption &&
                   control.size() == QSize(46, 36) && caption->rect().contains(control) &&
                   commands->widgetForAction(compress)->size() == QSize(104, 34) && entry &&
                   !entry->text(1).isEmpty() && !entry->icon(0).isNull();
        };
        if (!Listing::parentRow(mainList->row(mainList->topLevelItem(0))))
            return 32;
        if (!checkLayout() || files.first()->text(1) != "TXT" || files.first()->text(3).isEmpty())
            return 29;
        // Stress the caption at the minimum supported width. Use view-only
        // tabs to exercise overflow without browsing more locations.
        {
            QSignalBlocker guard(tabs);
            const QSize normal = size();
            resize(minimumSize());
            while (tabs->count() < 8) {
                tabs->insertPage();
                tabs->setTabText(tabs->count() - 1, "Sample");
            }
            tabs->setMaximumWidth(tabs->count() * metrics::tabWidth);
            tabs->refreshArt();
            if (!snapshot("caption-compact") || !checkLayout())
                return 54;
            for (int i = 0; i < tabs->count(); ++i) {
                const auto r = tabs->tabRect(i);
                auto *close = tabs->tabButton(i, QTabBar::RightSide);
                if (!tabs->rect().contains(r) || !close || !r.contains(close->geometry()) ||
                    childAt(close->mapTo(this, close->rect().center())) != close ||
                    close->x() - r.x() < metrics::icon + metrics::gutter / 2)
                    return 56;
            }
            for (auto *action : caption->actions()) {
                auto *button = qobject_cast<QToolButton *>(caption->widgetForAction(action));
                if (button && (!button->isVisible() || button->height() != metrics::caption ||
                               childAt(button->mapTo(this, button->rect().center())) != button))
                    return 55;
            }
            populateTabs();
            resize(normal);
            QCoreApplication::processEvents();
        }
        const auto toolbarSize = commands->size();
        const auto primarySize = commands->widgetForAction(compress)->size();
        applyTheme(true);
        if (!snapshot("dark") || !checkLayout() || toolbarSize != commands->size() ||
            commands->widgetForAction(compress)->size() != primarySize)
            return 26;
        if (!menuCheck(true))
            return 7;
        if (!toggle() || files.first()->checkState(0) != Qt::Unchecked)
            return 8;
        send("all");
        if (!settled() || view["selected"].toInt() < 2 || !menuCheck(false))
            return 9;
        send("none");
        if (!settled())
            return 10;
        send("paneSplit");
        if (!settled() || !peer->isVisible() || tabs->count() != 2)
            return 11;
        auto id = panes["PeerID"].toInt();
        const auto owner = active;
        pressKey(mainList, Qt::Key_F6);
        if (!settled() || active != id) return 61;
        pressKey(mainList, Qt::Key_F6);
        if (!settled() || active != owner) return 62;
        quickLook(true);
        pressKey(preview, Qt::Key_Tab, Qt::ControlModifier);
        if (!settled() || expanded || active != id) return 57;
        pressKey(mainList, Qt::Key_Backtab, Qt::ControlModifier | Qt::ShiftModifier);
        if (!settled() || !expanded || active != owner) return 58;
        quickLook(false, false);
        if (inspector->isVisible()) return 59;
        quickLook(true);
        quickLook(false, true);
        if (!inspector->isVisible()) return 60;
        send("paneDock", id, "top");
        if (!settled() || split->orientation() != Qt::Vertical)
            return 12;
        const auto summary = preview->toPlainText();
        if (!summary.contains("文件夹") || !summary.contains("大小") || !summary.contains("文件\n") ||
            !snapshot("split"))
            return 31;
        send("paneKeep", id);
        if (!settled() || tabs->count() != 1 || active != id || peer->isVisible())
            return 13;
        auto sample = mainList->findItems("example.txt", Qt::MatchExactly);
        if (sample.size() != 1)
            return 14;
        mainList->pick(mainList->row(sample.first()), false);
        if (!settled() || view["selected"].toInt() != 1)
            return 15;
        send("packNow");
        if (!settled() || !outputs->isVisible() || view["selected"].toInt() != 1 ||
            !QFile::exists("sample/example.zip"))
            return 16;
        auto result = strings(view["paths"]);
        if (result.size() != 1 || !result.first().endsWith("/example.zip"))
            return 17;
        grab().save("packed.png");
        send("open", 0, result.first());
        if (!settled() || !view["archive"].toBool())
            return 18;
        send("test");
        if (!settled())
            return 19;
        if (!lock->isEnabled())
            return 20;
        if (!lock->isChecked())
            lock->trigger();
        if (!settled() || !add->isEnabled() || !save->isEnabled())
            return 21;
        QFile extra("additional.txt");
        if (!extra.open(QIODevice::WriteOnly) || extra.write("extra") != 5)
            return 22;
        extra.close();
        sendPaths("add", {QFileInfo(extra).absoluteFilePath()});
        if (!settled() || mainList->findItems("additional.txt", Qt::MatchExactly).isEmpty())
            return 23;
        saveTo(QDir::current().absoluteFilePath("edited.zip"), "fast", {});
        if (!settled() || !QFile::exists("edited.zip") || !outputs->isVisible())
            return 24;
        send("test");
        if (!settled())
            return 25;
        send("home");
        if (!settled() || !snapshot("home-dark"))
            return 27;
        applyTheme(false);
        if (!snapshot("home"))
            return 28;
        foldarc::Settings panel(this, view["prefs"].toObject());
        panel.command = [this](QString id, QString action) { settingsAction(id, action); };
        preferences = &panel;
        panel.show();
        send("plugins");
        if (!settled() || view["plugins"].toArray().size() < 3)
            return 44;
        auto officeID = view["plugins"].toArray().first().toObject()["id"].toString();
        if (!panel.grab().save("plugins.png"))
            return 45;
        QToolButton *history = nullptr;
        for (auto *button : panel.findChildren<QToolButton *>())
            if (button->property("accessKey").toString() == "releaseNotes")
                history = button;
        if (!history)
            return 80;
        history->click();
        if (!settled())
            return 81;
        auto *versions = panel.findChild<QComboBox *>("releaseVersions");
        auto *notes = panel.findChild<QTextBrowser *>("releaseBody");
        if (!versions || !notes || versions->findData("1.6.2") < 0)
            return 82;
        versions->setCurrentIndex(versions->findData("1.6.2"));
        if (!notes->toPlainText().contains("1.6.2-rust.15") ||
            !notes->toPlainText().contains("1.6.2-rust.1 ·") || !panel.grab().save("release-history.png"))
            return 83;
        QKeyEvent escape(QEvent::KeyPress, Qt::Key_Escape, Qt::NoModifier);
        QApplication::sendEvent(&panel, &escape);
        if (!history->isVisible())
            return 84;
        settingsAction(officeID, "off");
        if (!settled() || view["plugins"].toArray().first().toObject()["enabled"].toBool())
            return 46;
        settingsAction(officeID, "on");
        if (!settled() || !view["plugins"].toArray().first().toObject()["enabled"].toBool())
            return 47;
        panel.hide();
        preferences = nullptr;
        send("pluginsClosed");
        if (!settled())
            return 48;
        if (QFile::exists("documents/report.docx")) {
            send("open", 0, QFileInfo("documents").absoluteFilePath());
            if (!settled())
                return 49;
            auto docs = mainList->findItems("report.docx", Qt::MatchExactly);
            if (docs.size() != 1) {
                qWarning() << view["address"] << view["rows"].toArray().size() << view["title"];
                return 50;
            }
            mainList->pick(mainList->row(docs.first()), false);
            if (!settled() || !reader->hasImage() || !snapshot("document") ||
                !reader->paintedText.join("").contains("文档预览与表格") ||
                !reader->verifyText("文档预览与表格") || !view["localFolder"].toBool() ||
                !tabs->isVisible() || tree->property("path").toString() != view["folderPath"].toString()) {
                qWarning() << "document" << reader->paintedText << tabs->isVisible() << view["folderPath"]
                           << tree->property("path");
                return 51;
            }
            if (qEnvironmentVariableIsSet("FOLDARC_MEASURE")) {
                QEventLoop hold;
                QTimer::singleShot(350, &hold, &QEventLoop::quit);
                hold.exec();
            }
        }
        if (view["home"].toBool()) {
            send("open", 0, QFileInfo("sample").absoluteFilePath());
            if (!settled())
                return 49;
        }
        // Drive the same tree action as a user. Display names stay out of the
        // path field, including when the real volume has a localized name.
        const auto root = QDir::rootPath();
        const auto index = directories->index(root);
        const auto label = index.data(Qt::DisplayRole).toString();
        if (!index.isValid() || label.isEmpty() || label == root ||
            index.data(Qt::DecorationRole).value<QIcon>().isNull() || directories->filePath(index) != root)
            return 53;
        emit tree->clicked(index);
        if (!settled() || view["folderPath"].toString() != root || path->text() != root ||
            tabs->tabText(tabs->currentIndex()) != label || detailsTitle->toolTip() != label ||
            !windowTitle().startsWith(label) || !snapshot("volume")) {
            qWarning() << "Volume" << label << path->text() << tabs->tabText(tabs->currentIndex())
                       << detailsTitle->toolTip() << windowTitle();
            return 54;
        }
        addressField->beginEditing();
        QCoreApplication::processEvents();
        if (path->text() != root || path->selectedText() != root)
            return 55;
        mainList->setFocus();
        upAction->trigger();
        if (!settled() || !view["locationGrid"].toBool())
            return 56;
        for (int i = 0; i < mainList->topLevelItemCount(); ++i) {
            auto *item = mainList->topLevelItem(i);
            if (Listing::path(mainList->row(item)) == root)
                return item->text(0) == label ? 0 : 57;
        }
        return 58;
    }
#endif
    Desktop() {
        setAcceptDrops(true);
        metrics::configureWindow(*this);
        configureTransfer();
        navigation->setObjectName("navigation");
        outputs->setObjectName("results");
        for (auto *bar : {caption, commands, navigation}) {
            bar->setMovable(false);
            bar->setFloatable(false);
            bar->setFixedHeight(bar == caption
                                    ? metrics::caption
                                    : (bar == navigation ? metrics::navigation : metrics::command));
            bar->setIconSize(bar == commands ? QSize(18, 18) : QSize(16, 16));
            bar->layout()->setContentsMargins(0, 0, 0, 0);
        }
        insertToolBarBreak(commands);
        insertToolBarBreak(navigation);
        statusBar()->setFixedHeight(metrics::status);
        statusBar()->setSizeGripEnabled(false);
        setMinimumSize(880, 560);
        auto inset = [](QToolBar *bar, int width, int height) {
            auto *spacer = new QWidget;
            spacer->setFixedSize(width, height);
            bar->addWidget(spacer);
        };
        inset(caption, metrics::gutter, metrics::caption);
        inset(commands, metrics::gutter, metrics::command);
        inset(navigation, metrics::gutter, metrics::command);
        createActions();
        inset(commands, metrics::gutter, metrics::command);
        inset(navigation, metrics::gutter, metrics::command);
        divide->setCheckable(true);
        createPanels();
        for (auto *panel : {folders, inspector}) {
            panel->hide();
            connect(panel->toggleViewAction(), &QAction::triggered, this,
                    [panel](bool shown) { panel->setProperty("hiddenByUser", !shown); });
        }
        auto *body = new QWidget;
        auto *layout = new QVBoxLayout(body);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        setCentralWidget(body);
        layout->addWidget(pages);
        auto *home = new QWidget;
        home->setObjectName("home");
        auto *grid = new QGridLayout(home);
        grid->setContentsMargins(31, 12, 31, 24);
        grid->setSpacing(17);
        grid->setRowStretch(0, 3);
        grid->setRowStretch(1, 2);
        grid->setColumnStretch(0, 1);
        grid->setColumnStretch(1, 1);
        using Card = foldarc::HomeCard;
        auto card = [this, grid](Card::Kind kind, int row, int column, int span, auto fn) {
            auto *button = new Card(kind);
            grid->addWidget(button, row, column, 1, span);
            connect(button, &Card::clicked, this, fn);
        };
        card(Card::Open, 0, 0, 2, [this] { open(); });
        card(Card::New, 1, 0, 1, [this] { send("new"); });
        card(Card::Manager, 1, 1, 1, [this] { send("manager"); });
        pages->addWidget(home);
        pages->addWidget(split);
        split->addWidget(mainList);
        split->addWidget(peer);
        split->setChildrenCollapsible(false);
        auto *box = details;
        box->setObjectName("details");
        auto *meta = new QVBoxLayout(box);
        meta->setContentsMargins(0, 0, 0, 0);
        meta->setSpacing(0);
        art->setObjectName("previewArt");
        art->setAlignment(Qt::AlignCenter);
        art->setFixedHeight(124);
        meta->addWidget(art);
        detailsTitle->setObjectName("previewTitle");
        detailsMeta->setObjectName("previewMeta");
        for (auto *label : {detailsTitle, detailsMeta}) {
            label->setTextFormat(Qt::PlainText);
            label->setIndent(15);
            label->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
            meta->addWidget(label);
        }
        meta->insertSpacing(1, 10);
        meta->addSpacing(5);
        reader->jump = [this](int page) { send("jumpPreview", 0, QString::number(page)); };
        meta->addWidget(reader, 1);
        connect(&factsPoll, &QTimer::timeout, this, [this] {
            auto rows = facts.take();
            if (!rows)
                return;
            factsPoll.stop();
            for (const auto &row : *rows)
                currentFacts.append(QJsonObject{{"label", QString::fromStdString(row.first)},
                                                {"value", QString::fromStdString(row.second)}});
            if (view["text"].toString().isEmpty() && !reader->hasImage() && !currentFacts.isEmpty())
                showDetails({}, currentFacts);
        });
        inspector->setMinimumWidth(195);
        auto holder = [](QWidget *parent) {
            auto *layout = new QVBoxLayout(parent);
            layout->setContentsMargins(0, 0, 0, 0);
            layout->setSpacing(0);
            return layout;
        };
        inspector->setWidget(new QWidget);
        dockLayout = holder(inspector->widget());
        dockLayout->addWidget(box);
        lookLayout = holder(lookPage);
        pages->addWidget(lookPage);
        auto header = [this](QDockWidget *dock, bool full) {
            auto *head = new QWidget;
            head->setObjectName("panelHeader");
            head->setFixedHeight(metrics::header);
            auto *h = new QHBoxLayout(head);
            h->setContentsMargins(12, 0, 6, 0);
            h->addWidget(new QLabel(full ? "快速查看" : dock->windowTitle()), 1);
            auto action = [head, h](QString name, QString icon, auto run) {
                auto *a = new QAction(name, head);
                bindIcon(a, icon);
                connect(a, &QAction::triggered, head, run);
                h->addWidget(foldarc::tool(head, a, 28, 28));
                return a;
            };
            if (dock == inspector) {
                propertiesActions << action("属性", "info", [this] { selectedProperties(); });
                action(full ? "收起快速查看" : "快速查看", full ? "shrink" : "expand",
                       [this, full] { quickLook(!full, true); });
                action("关闭预览栏", "close", [this] { quickLook(false, false); });
            } else {
                action("关闭目录栏", "close", [dock] { dock->toggleViewAction()->trigger(); });
            }
            return head;
        };
        for (auto *dock : {folders, inspector})
            dock->setTitleBarWidget(header(dock, false));
        lookLayout->addWidget(header(inspector, true));
        inspector->setFeatures(QDockWidget::DockWidgetClosable);
        addDockWidget(Qt::RightDockWidgetArea, inspector);
        progress->setRange(0, 0);
        progress->setMaximumHeight(5);
        progress->hide();
        statusBar()->addPermanentWidget(progress);
        poll.setSingleShot(true);
        resizeDelay.setSingleShot(true);
        connect(&poll, &QTimer::timeout, this, [this] { send("state"); });
        connect(split, &QSplitter::splitterMoved, this, [this] { resizeDelay.start(120); });
        connect(&resizeDelay, &QTimer::timeout, this, [this] {
            auto sizes = split->sizes();
            if (sizes.size() == 2 && panes["Split"].toBool())
                send("paneResize", panes["PeerID"].toInt(),
                     QString::number(1000 * sizes[0] / qMax(1, sizes[0] + sizes[1])));
        });
        tabs->openFolder = [this](QString folder) { send("paneFolder", 0, folder); };
        connect(tabs, &QTabBar::customContextMenuRequested, this, &Desktop::tabMenu);
        connect(tabs, &QTabBar::currentChanged, this, [this](int i) {
            if (i >= 0)
                send("paneSelect", tabs->tabData(i).toJsonObject()["ID"].toInt());
        });
        connect(tabs, &QTabBar::tabCloseRequested, this,
                [this](int i) { send("paneClose", tabs->tabData(i).toJsonObject()["ID"].toInt()); });
        connect(peer, &QTreeWidget::itemActivated, this, [this](auto *item, int) {
            const auto row = peer->row(item);
            if (Listing::parentRow(row))
                send("paneUp");
            else
                send("paneOpen", Listing::id(row));
        });
        for (auto *list : {mainList, peer}) {
            connect(list, &QWidget::customContextMenuRequested, this,
                    [this, list](QPoint p) { listMenu(list, p); });
            list->columns->toggle = [this, list](bool all) {
                if (list == peer)
                    send("paneActivate");
                send(all ? "all" : "none");
            };
            list->focusParent = [this, list] {
                if (list == peer)
                    send("paneActivate");
                send("none");
            };
            list->pick = [this, list](Frame row, bool toggle) {
                send(list == peer ? "panePick" : "select", Listing::id(row), {}, {}, toggle);
            };
            connect(list, &QTreeWidget::itemClicked, this, [list](auto *item, int) {
                if (!Listing::parentRow(list->row(item)))
                    list->pick(list->row(item), false);
            });
        }
        connect(mainList, &QTreeWidget::itemActivated, this,
                [this](auto *item, int) { enter(mainList->row(item)); });

        for (auto *list : {mainList, peer})
            connect(list->header(), &QHeaderView::sectionClicked, this, [this, list](int i) {
                if (list == peer)
                    send("paneActivate");
                send("sort", 0, QStringList{"name", "type", "size", "modified"}.at(i));
            });
        connect(&input, &QSocketNotifier::activated, this, [this] { receive(); });
        resize(1180, 726);
        resizeDocks({folders, inspector}, {metrics::tree, metrics::details}, Qt::Horizontal);
        platform::installWindowControls(*this, *caption);
        installKeyboard();
        applyTheme(foldarc::night);
        mainList->setFocus();
        queue.enqueue(Frame{{"op", "state"}, {"locationNames", foldarc::locationNames()}});
        pump();
    }
};

int main(int argc, char **argv) {
    QApplication app(argc, argv);
    app.setApplicationName("FoldArc");
    app.setStyle(new foldarc::DesktopStyle);
    app.setWindowIcon(QIcon(":/foldarc/mark.png"));
    const auto systemDark = app.palette().color(QPalette::Window).lightness() < 128;
    app.setFont(metrics::interfaceFont());
    foldarc::setTheme(QSettings("FoldArc", "Desktop").value("dark", systemDark).toBool());
    Desktop window;
    window.show();
#ifdef FOLDARC_UI_TEST
    QTimer::singleShot(400, &window, [&] {
        if (qEnvironmentVariableIsSet("FOLDARC_VERIFY_FRAME")) {
            app.exit(platform::verifyDecoration(window) ? 0 : 40);
            return;
        }
        const int code = window.verify();
        if (code)
            qWarning() << "desktop test step" << code;
        app.exit(code);
    });
#endif
    return app.exec();
}
